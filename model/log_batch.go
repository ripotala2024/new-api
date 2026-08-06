package model

import (
	"errors"

	"github.com/QuantumNous/new-api/dto"
)

// LogBatchMaxSize 是单次批量写入的条数上限。上限存在的原因有两个：
// 一是 IN 子句的参数个数在各数据库都有上界（SQLite 默认 999 变量，故去重查询按 chunk 拆分）；
// 二是限制单请求体积，避免同步侧一次投递把内存与网络打满。
const LogBatchMaxSize = 1000

// logBatchDedupChunk 是去重查询单批放入 IN 子句的 request_id 个数。
// SQLite 默认 SQLITE_MAX_VARIABLE_NUMBER 为 999，留出余量取 500，MySQL/PG 亦安全。
const logBatchDedupChunk = 500

// ErrLogBatchSiteRequired 表示批次中存在 site 为空的条目。
// site 为空是本站自产日志的标记（createLog 在 site 为空时填 common.SiteName，
// 未配 SITE_NAME 的站点其日志 site 即为空串），归档写入必须显式带来源站标识，
// 否则归档数据会与目标站自产日志混为一体，无法再区分、无法回滚。
var ErrLogBatchSiteRequired = errors.New("site is required for archived log")

// ErrLogBatchRequestIdRequired 表示批次中存在 request_id 为空的条目。
// request_id 是幂等键的一半，缺失则该条无法去重，重叠窗口会导致重复写入。
var ErrLogBatchRequestIdRequired = errors.New("request_id is required for archived log")

// BatchInsertLogs 把归档日志按 (site, request_id) 幂等写入日志库，返回实际写入与跳过条数。
//
// 幂等实现为「先查已存在集合再写差集」，而非依赖唯一索引：
// logs 表在 (site, request_id) 上没有唯一约束，且存量数据不保证该组合唯一
// （本站日志 site 恒为同一值，历史 request_id 亦可能重复），加约束会导致迁移失败。
// 同步任务单实例串行投递，不存在并发写同一 request_id 的竞态。
//
// 批内重复也一并去除：同一 request_id 在同批出现多次时只写第一条，
// 否则「查库不存在 → 全部写入」会把批内重复项一起落库。
func BatchInsertLogs(items []dto.LogBatchItem) (inserted int, skipped int, err error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	if len(items) > LogBatchMaxSize {
		return 0, 0, errors.New("batch size exceeds limit")
	}

	bySite := make(map[string][]string, 1)
	for i := range items {
		if items[i].Site == "" {
			return 0, 0, ErrLogBatchSiteRequired
		}
		if items[i].RequestId == "" {
			return 0, 0, ErrLogBatchRequestIdRequired
		}
		bySite[items[i].Site] = append(bySite[items[i].Site], items[i].RequestId)
	}

	// 已存在集合按 site 分组查询：幂等键是 (site, request_id) 组合，
	// 跨 site 的相同 request_id 是不同日志，不能相互去重。
	existing := make(map[logBatchKey]struct{})
	for site, requestIds := range bySite {
		if err := loadExistingLogKeys(site, requestIds, existing); err != nil {
			return 0, 0, err
		}
	}

	toInsert := make([]*Log, 0, len(items))
	for i := range items {
		key := logBatchKey{Site: items[i].Site, RequestId: items[i].RequestId}
		if _, dup := existing[key]; dup {
			skipped++
			continue
		}
		// 登记到 existing，让批内后续同键条目也走 skipped 分支。
		existing[key] = struct{}{}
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

// logBatchKey 是幂等键 (site, request_id)。
type logBatchKey struct {
	Site      string
	RequestId string
}

// loadExistingLogKeys 查出某 site 下已存在的 request_id，写入 out。
// requestIds 按 logBatchDedupChunk 拆批，避免 IN 子句变量数超出数据库上限。
func loadExistingLogKeys(site string, requestIds []string, out map[logBatchKey]struct{}) error {
	for start := 0; start < len(requestIds); start += logBatchDedupChunk {
		end := start + logBatchDedupChunk
		if end > len(requestIds) {
			end = len(requestIds)
		}
		var found []string
		err := LOG_DB.Model(&Log{}).
			Where("site = ? AND request_id IN ?", site, requestIds[start:end]).
			Pluck("request_id", &found).Error
		if err != nil {
			return err
		}
		for _, rid := range found {
			out[logBatchKey{Site: site, RequestId: rid}] = struct{}{}
		}
	}
	return nil
}

// newArchivedLog 把请求条目转为待写入的 Log。
// 不设 Id（目标库自增）与 ChannelName（gorm:"->" 只读投影，由 channel 表反查）。
func newArchivedLog(item dto.LogBatchItem) *Log {
	return &Log{
		UserId:            item.UserId,
		CreatedAt:         item.CreatedAt,
		Type:              item.Type,
		Content:           item.Content,
		Username:          item.Username,
		TokenName:         item.TokenName,
		ModelName:         item.ModelName,
		Quota:             item.Quota,
		PromptTokens:      item.PromptTokens,
		CompletionTokens:  item.CompletionTokens,
		UseTime:           item.UseTime,
		IsStream:          item.IsStream,
		ChannelId:         item.ChannelId,
		TokenId:           item.TokenId,
		Group:             item.Group,
		Ip:                item.Ip,
		RequestId:         item.RequestId,
		UpstreamRequestId: item.UpstreamRequestId,
		Other:             item.Other,
		Site:              item.Site,
	}
}
