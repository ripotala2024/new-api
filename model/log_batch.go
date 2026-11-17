package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

// LogBatchMaxSize 是单次批量写入的条数上限。上限存在的原因有两个：
// 一是 IN 子句的参数个数在各数据库都有上界（SQLite 默认 999 变量，故去重查询按 chunk 拆分）；
// 二是限制单请求体积，避免同步侧一次投递把内存与网络打满。
const LogBatchMaxSize = 1000

// logBatchDedupChunk 是去重查询单批放入 IN 子句的键个数。
// SQLite 默认 SQLITE_MAX_VARIABLE_NUMBER 为 999，留出余量取 500，MySQL/PG 亦安全。
const logBatchDedupChunk = 500

// ErrLogBatchSiteRequired 表示批次中存在 site 为空的条目。
// site 为空是本站自产日志的标记（createLog 在 site 为空时填 common.SiteName，
// 未配 SITE_NAME 的站点其日志 site 即为空串），归档写入必须显式带来源站标识，
// 否则归档数据会与目标站自产日志混为一体，无法再区分、无法回滚。
var ErrLogBatchSiteRequired = errors.New("site is required for archived log")

// ErrLogBatchIdentityRequired 表示批次中存在既无 source_id 又无 request_id 的条目。
// 两者皆缺时该条无法参与幂等去重，重叠窗口会导致它被反复写入。
var ErrLogBatchIdentityRequired = errors.New("source_id or request_id is required for archived log")

// BatchInsertLogs 把归档日志幂等写入日志库，返回实际写入与跳过条数。
//
// # 幂等键
//
// 首选 (site, source_id)——源站主键在源站内唯一，配上来源站标识即全局唯一，
// 且不依赖任何业务字段取值，能保证「一行源日志对应一行归档」。
//
// 不能用 (site, request_id)：request_id 标识一次「客户端请求」而非一行日志，
// 取自 gin context 且整个请求生命周期固定，故渠道降级/重试链上每次尝试都共用同一个
// （见 RecordErrorLog）。以它去重会让一次三渠道降级产生的 4 行错误日志只落地 1 行，
// 永久丢失「依次试了哪些渠道、各自如何失败」——而这恰是归档库排查上游可用性的依据。
//
// source_id 为 0 时回落到 (site, request_id)：源站日志库为 ClickHouse 时
// GetAllLogs 返回的 id 是按页重排的展示序号而非真主键（见 assignDisplayLogIds），
// 同步侧不得投递该值。此时退化为每请求一条，是有意的安全取舍——
// 宁可少存重试明细，也不能因序号碰撞误吞不相关的日志。
//
// # 实现
//
// 幂等靠「先查已存在集合再写差集」，而非依赖唯一索引：logs 表在这两组键上都没有
// 唯一约束，且存量数据不保证唯一（本站日志 site 恒为同一值、source_id 恒为 0），
// 加约束会导致迁移失败。同步任务单实例串行投递，不存在并发写同一键的竞态。
//
// 批内重复一并去除：同一键在同批出现多次时只写第一条，
// 否则「查库不存在 → 全部写入」会把批内重复项一起落库。
func BatchInsertLogs(items []dto.LogBatchItem) (inserted int, skipped int, err error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	if len(items) > LogBatchMaxSize {
		return 0, 0, errors.New("batch size exceeds limit")
	}

	// 按 site 分组收集两类键：幂等键含 site，跨 site 的相同 source_id/request_id
	// 属于不同来源站的不同日志，不能相互去重。
	sourceIdsBySite := make(map[string][]int64, 1)
	requestIdsBySite := make(map[string][]string, 1)
	for i := range items {
		if items[i].Site == "" {
			return 0, 0, ErrLogBatchSiteRequired
		}
		if items[i].SourceId > 0 {
			sourceIdsBySite[items[i].Site] = append(sourceIdsBySite[items[i].Site], items[i].SourceId)
			continue
		}
		if items[i].RequestId == "" {
			return 0, 0, ErrLogBatchIdentityRequired
		}
		requestIdsBySite[items[i].Site] = append(requestIdsBySite[items[i].Site], items[i].RequestId)
	}

	existingSources := make(map[logBatchSourceKey]struct{})
	for site, ids := range sourceIdsBySite {
		if err := loadExistingSourceIds(site, ids, existingSources); err != nil {
			return 0, 0, err
		}
	}
	existingRequests := make(map[logBatchRequestKey]struct{})
	for site, ids := range requestIdsBySite {
		if err := loadExistingRequestIds(site, ids, existingRequests); err != nil {
			return 0, 0, err
		}
	}

	toInsert := make([]*Log, 0, len(items))
	for i := range items {
		if items[i].SourceId > 0 {
			key := logBatchSourceKey{Site: items[i].Site, SourceId: items[i].SourceId}
			if _, dup := existingSources[key]; dup {
				skipped++
				continue
			}
			// 登记到已存在集合，让批内后续同键条目也走 skipped 分支。
			existingSources[key] = struct{}{}
		} else {
			key := logBatchRequestKey{Site: items[i].Site, RequestId: items[i].RequestId}
			if _, dup := existingRequests[key]; dup {
				skipped++
				continue
			}
			existingRequests[key] = struct{}{}
		}
		toInsert = append(toInsert, newArchivedLog(items[i]))
	}

	if len(toInsert) == 0 {
		return 0, skipped, nil
	}
	if err := LOG_DB.CreateInBatches(toInsert, logBatchDedupChunk).Error; err != nil {
		return 0, skipped, err
	}
	return len(toInsert), skipped, nil
}

// logBatchSourceKey 是首选幂等键 (site, source_id)。
type logBatchSourceKey struct {
	Site     string
	SourceId int64
}

// logBatchRequestKey 是回落幂等键 (site, request_id)，仅在 source_id 缺失时使用。
type logBatchRequestKey struct {
	Site      string
	RequestId string
}

// loadExistingSourceIds 查出某 site 下已存在的 source_id，写入 out。
// 按 logBatchDedupChunk 拆批，避免 IN 子句变量数超出数据库上限。
func loadExistingSourceIds(site string, sourceIds []int64, out map[logBatchSourceKey]struct{}) error {
	for start := 0; start < len(sourceIds); start += logBatchDedupChunk {
		end := start + logBatchDedupChunk
		if end > len(sourceIds) {
			end = len(sourceIds)
		}
		var found []int64
		err := LOG_DB.Model(&Log{}).
			Where("site = ? AND source_id IN ?", site, sourceIds[start:end]).
			Pluck("source_id", &found).Error
		if err != nil {
			return err
		}
		for _, id := range found {
			out[logBatchSourceKey{Site: site, SourceId: id}] = struct{}{}
		}
	}
	return nil
}

// loadExistingRequestIds 查出某 site 下已存在的 request_id，写入 out。
// 仅比对 source_id=0 的行：source_id 有值的归档行走 source_id 去重，
// 若把它们的 request_id 也算作已存在，重试链上的后续行会被误判为重复。
func loadExistingRequestIds(site string, requestIds []string, out map[logBatchRequestKey]struct{}) error {
	for start := 0; start < len(requestIds); start += logBatchDedupChunk {
		end := start + logBatchDedupChunk
		if end > len(requestIds) {
			end = len(requestIds)
		}
		var found []string
		err := LOG_DB.Model(&Log{}).
			Where("site = ? AND source_id = 0 AND request_id IN ?", site, requestIds[start:end]).
			Pluck("request_id", &found).Error
		if err != nil {
			return err
		}
		for _, rid := range found {
			out[logBatchRequestKey{Site: site, RequestId: rid}] = struct{}{}
		}
	}
	return nil
}

// newArchivedLog 把请求条目转为待写入的 Log。
// 不设 Id（目标库自增）与 ChannelName（gorm:"->" 只读投影，由 channel 表反查）。
func newArchivedLog(item dto.LogBatchItem) *Log {
	return &Log{
		UserId:              item.UserId,
		CreatedAt:           item.CreatedAt,
		Type:                item.Type,
		Content:             item.Content,
		Username:            item.Username,
		TokenName:           item.TokenName,
		ModelName:           item.ModelName,
		Quota:               item.Quota,
		PromptTokens:        item.PromptTokens,
		CompletionTokens:    item.CompletionTokens,
		UseTime:             item.UseTime,
		IsStream:            item.IsStream,
		ChannelId:           item.ChannelId,
		TokenId:             item.TokenId,
		Group:               item.Group,
		Ip:                  item.Ip,
		RequestId:           item.RequestId,
		UpstreamRequestId:   item.UpstreamRequestId,
		Other:               item.Other,
		UsageBackfillStatus: UsageBackfillStatusFromOther(item.Other),
		Site:                item.Site,
		SourceId:            item.SourceId,
		FrtMs:               frtMsFromOther(item.Other),
		StreamError:         StreamErrorFromOther(item.Other),
	}
}

// frtMsFromOther 从归档日志的 other JSON 中取出首字延迟（毫秒）填入物化列。
//
// 归档日志由源站以整条记录投递，other 里已含 frt，但 frt_ms 是本站的物化列，
// 源站不会带。首字统计只认物化列（见 buildFrtExprs），此处不填会让所有跨站
// 归档的流式日志被统计排除。
// 取值口径与 RecordConsumeLog 一致：仅 frt > 0 落库，断流哨兵值（-1000）与
// 缺失一律为 NULL。
func frtMsFromOther(other string) *float64 {
	if other == "" || other == "{}" {
		return nil
	}
	parsed := make(map[string]any)
	if err := common.UnmarshalJsonStr(other, &parsed); err != nil {
		// 解析失败不影响归档主流程：该条首字不参与统计，其余字段照常入库。
		return nil
	}
	frt, ok := parsed["frt"].(float64)
	if !ok || frt <= 0 {
		return nil
	}
	return &frt
}

// StreamErrorFromOther 从 other JSON 中取出流异常标记填入物化列 stream_error。
//
// Other.stream_status 由 service/log_info_generate.go 的 appendStreamStatus 写入，
// 仅流式请求才有，形如 {"status":"ok"|"error", "end_reason":...}。
// 这里是该物化列的唯一取值口径：自产日志（RecordConsumeLog）、跨站归档
// （newArchivedLog）、历史回填（BackfillStreamErrorForWeek 的 SQL 等价实现）都必须
// 与之一致，否则统计口径会随写入路径漂移。
// 返回 nil（列为 NULL）表示「本行无流状态可判定」：非流式请求、非消费日志、
// other 缺失或解析失败。流异常统计以 stream_error = true 计数，NULL 行自然不计入。
func StreamErrorFromOther(other string) *bool {
	if other == "" || other == "{}" {
		return nil
	}
	parsed := make(map[string]any)
	if err := common.UnmarshalJsonStr(other, &parsed); err != nil {
		// 解析失败不影响主流程：该条不参与流异常统计，其余字段照常入库。
		return nil
	}
	streamStatus, ok := parsed["stream_status"].(map[string]any)
	if !ok {
		return nil
	}
	status, ok := streamStatus["status"].(string)
	if !ok {
		return nil
	}
	isError := status == "error"
	return &isError
}
