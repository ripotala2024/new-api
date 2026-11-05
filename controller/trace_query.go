package controller

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/gin-gonic/gin"
)

var (
	ossClientCache *oss.Client
	ossBucketCache *oss.Bucket
	ossClientMutex sync.Mutex
)

// errTraceOSSNotConfigured 表示部署方没开启轨迹存储，属于正常状态而非故障。
// 调用方必须用 errors.Is 区分它与真正的 OSS 故障（凭证错误、endpoint 不可达），
// 不要匹配错误文案。
var errTraceOSSNotConfigured = errors.New("trace OSS storage is not configured")

// errTraceTokenForbidden 表示调用者请求的 token 不在其可见范围内 —— 不存在，
// 或者属于别的用户。为不泄漏「该 token 是否存在」，调用方按空结果响应而非 404/403。
var errTraceTokenForbidden = errors.New("token is not visible to caller")

// traceQueryPendingHint 提示调用方「查不到不等于没有」：记录要等会话静默
// TRACE_SESSION_TIMEOUT 秒（默认 30 分钟）后才由 trace-uploader 归档进 OSS。
const traceQueryPendingHint = "最近的记录需等会话静默后才归档到对象存储，可能尚未可见"

// traceTokenScopeLimit 限制一次查询最多展开多少个本人 token 前缀，避免
// token 极多的用户把一次列表查询放大成上千次 ListObjects。
const traceTokenScopeLimit = 200

// ListTraces returns session traces for admin/console query.
// All filters are optional — empty query returns recent records.
// GET /api/traces?token_id=&token_name=&token_key=&session_id=&start_time=&end_time=&limit=
func ListTraces(c *gin.Context) {
	if !traceQueryAllowed(c) {
		return
	}
	callerUserID, restrict := traceCallerScope(c)
	filter := traceFilter{
		TokenID:          parseOptionalInt(c.Query("token_id")),
		TokenName:        strings.TrimSpace(c.Query("token_name")),
		TokenKey:         normalizeTokenKeyQuery(c.Query("token_key")),
		SessionID:        strings.TrimSpace(c.Query("session_id")),
		StartTime:        parseTimeQuery(c.Query("start_time")),
		EndTime:          parseTimeQuery(c.Query("end_time")),
		Limit:            parseTraceLimit(c.DefaultQuery("limit", "100")),
		CallerUserID:     callerUserID,
		RestrictToCaller: restrict,
	}
	respondTraceList(c, filter)
}

// traceCallerScope 读出鉴权中间件写入的调用者身份，决定本次查询的授权范围。
// 轨迹记录含完整请求/响应体，非管理员只能看自己名下 token 的轨迹。
func traceCallerScope(c *gin.Context) (userID int, restrictToCaller bool) {
	return c.GetInt("id"), c.GetInt("role") < common.RoleAdminUser
}

// traceQueryAllowed 是会话轨迹查询类接口的统一授权闸门。
//
// 判定顺序（任一不满足即拒绝，fail-closed）：
//  1. 全局开关 TRACE_ENABLED 必须开启；
//  2. 调用者的用户级开关 setting.record_trace 必须为 true。
//
// 管理员不例外：轨迹里含有用户会话正文，用户级开关关闭即视为未授权采集，
// 因此管理员同样被拒绝，避免绕过用户的显式选择。
//
// 返回 false 时已写入 403 响应，调用方只需直接 return。
func traceQueryAllowed(c *gin.Context) bool {
	if !common.TraceEnabled() {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "会话轨迹功能未开启",
		})
		return false
	}

	userID := c.GetInt("id")
	setting, err := model.GetUserSetting(userID, false)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "无法确认会话轨迹权限",
		})
		return false
	}

	if !setting.RecordTrace {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "当前账号未开启会话轨迹",
		})
		return false
	}

	return true
}

// GetTraces keeps path-style detail query for a single session.
// GET /api/traces/:token_id/:session_id?limit=N
func GetTraces(c *gin.Context) {
	if !traceQueryAllowed(c) {
		return
	}
	tokenID, err := strconv.Atoi(c.Param("token_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid token_id"})
		return
	}
	sessionID := c.Param("session_id")
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "session_id required"})
		return
	}
	callerUserID, restrict := traceCallerScope(c)
	respondTraceList(c, traceFilter{
		TokenID:          tokenID,
		SessionID:        sessionID,
		Limit:            parseTraceLimit(c.DefaultQuery("limit", "100")),
		CallerUserID:     callerUserID,
		RestrictToCaller: restrict,
	})
}

func respondTraceList(c *gin.Context, filter traceFilter) {
	tokenIndex, matchedIDs, resolveErr := resolveTokenIndex(filter)
	if resolveErr != nil {
		// 越权请求按空结果收场，不回显目标 token 是否存在。
		if errors.Is(resolveErr, errTraceTokenForbidden) {
			respondEmptyTraceList(c, "none")
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": resolveErr.Error()})
		return
	}
	if (filter.TokenName != "" || filter.TokenKey != "" || filter.RestrictToCaller) && len(matchedIDs) == 0 {
		respondEmptyTraceList(c, "none")
		return
	}
	if len(matchedIDs) > 0 {
		filter.AllowedTokenIDs = matchedIDs
	}
	filter.TokenIndex = tokenIndex

	if err := ensureOSSClient(); err != nil {
		// 未配置对象存储是有效的部署状态：返回空列表让前端提示「未配置」，
		// 而不是把一次正常的空查询变成 500。
		if errors.Is(err, errTraceOSSNotConfigured) {
			c.JSON(http.StatusOK, gin.H{
				"success":      true,
				"traces":       []map[string]interface{}{},
				"count":        0,
				"source":       "unconfigured",
				"message":      "轨迹对象存储未配置，无法查询历史轨迹",
				"pending_hint": traceQueryPendingHint,
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("OSS not available: %v", err),
		})
		return
	}

	traces, err := listTracesFromOSS(filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to list traces: %v", err),
		})
		return
	}

	sort.SliceStable(traces, func(i, j int) bool {
		return traceTimestamp(traces[i]) > traceTimestamp(traces[j])
	})
	if len(traces) > filter.Limit {
		traces = traces[:filter.Limit]
	}

	for i := range traces {
		tid := toInt(traces[i]["token_id"])
		if meta, ok := tokenIndex[tid]; ok {
			traces[i]["token_name"] = meta.Name
			traces[i]["token_key"] = model.MaskTokenKey(meta.Key)
		} else if tid > 0 {
			if t, err := model.GetTokenById(tid); err == nil && t != nil {
				traces[i]["token_name"] = t.Name
				traces[i]["token_key"] = t.GetMaskedKey()
				tokenIndex[tid] = tokenMeta{Name: t.Name, Key: t.Key}
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success":      true,
		"traces":       traces,
		"count":        len(traces),
		"source":       "oss",
		"pending_hint": traceQueryPendingHint,
	})
}

func respondEmptyTraceList(c *gin.Context, source string) {
	c.JSON(http.StatusOK, gin.H{
		"success":      true,
		"traces":       []map[string]interface{}{},
		"count":        0,
		"source":       source,
		"pending_hint": traceQueryPendingHint,
	})
}

type traceFilter struct {
	TokenID   int
	TokenName string
	TokenKey  string
	SessionID string
	StartTime int64
	EndTime   int64
	Limit     int
	// CallerUserID 是发起查询的登录用户 id。RestrictToCaller 为 true 时它是
	// 授权边界，不是可选的展示字段：为 0 会让本次查询匹配不到任何 token。
	CallerUserID int
	// RestrictToCaller 为 true 表示调用者不是管理员，本次查询必须收敛到
	// CallerUserID 名下的 token。由 traceCallerScope 依据角色判定，
	// 任何新增入口都必须显式设置，否则等于放开越权读取。
	RestrictToCaller bool
	// AllowedTokenIDs 是 resolveTokenIndex 解析出的最终可读 token 集合，
	// 已经过授权过滤，下游前缀构造与记录过滤都以它为准。
	AllowedTokenIDs map[int]struct{}
	// TokenIndex 是 resolveTokenIndex 解析出的 token 元数据索引，
	// 用于构造新格式的对象路径（包含 token_name）。
	TokenIndex map[int]tokenMeta
}

type tokenMeta struct {
	Name string
	Key  string
}

func resolveTokenIndex(f traceFilter) (map[int]tokenMeta, map[int]struct{}, error) {
	index := make(map[int]tokenMeta)
	matched := make(map[int]struct{})

	if f.TokenID > 0 {
		t, err := model.GetTokenById(f.TokenID)
		switch {
		case err == nil && t != nil && t.Id > 0:
			// 非管理员请求别人的 token，与请求不存在的 token 同样对待。
			if f.RestrictToCaller && t.UserId != f.CallerUserID {
				return index, matched, errTraceTokenForbidden
			}
			index[t.Id] = tokenMeta{Name: t.Name, Key: t.Key}
			matched[t.Id] = struct{}{}
		case f.RestrictToCaller:
			// token 查不到时无法证明归属，非管理员一律拒绝，不能放行到前缀构造。
			return index, matched, errTraceTokenForbidden
		default:
			// 管理员保留原行为：token 记录已删除但 OSS 里仍有历史轨迹时可查。
			matched[f.TokenID] = struct{}{}
		}
	}

	needNameOrKey := f.TokenName != "" || f.TokenKey != ""
	if !needNameOrKey && !(f.RestrictToCaller && f.TokenID == 0) {
		return index, matched, nil
	}

	var tokens []model.Token
	q := model.DB.Model(&model.Token{})
	if f.RestrictToCaller {
		q = q.Where("user_id = ?", f.CallerUserID)
	}
	if f.TokenName != "" {
		q = q.Where("name LIKE ?", "%"+escapeLike(f.TokenName)+"%")
	}
	if f.TokenKey != "" {
		q = q.Where(model.GetKeyCol()+" LIKE ?", "%"+escapeLike(f.TokenKey)+"%")
	}
	if f.TokenID > 0 {
		q = q.Where("id = ?", f.TokenID)
	}
	if err := q.Limit(traceTokenScopeLimit).Find(&tokens).Error; err != nil {
		return index, matched, err
	}

	if f.TokenID == 0 {
		matched = make(map[int]struct{})
	}
	for _, t := range tokens {
		index[t.Id] = tokenMeta{Name: t.Name, Key: t.Key}
		matched[t.Id] = struct{}{}
	}
	return index, matched, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}

func normalizeTokenKeyQuery(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "sk-")
	raw = strings.TrimPrefix(raw, "SK-")
	return raw
}

// resolveTraceQueryScope 把过滤条件解析成「授权后的过滤器 + ListObjects 前缀」。
//
// 之所以独立成函数：AllowedTokenIDs 与 TokenIndex 都是 buildTraceListPrefixes
// 的必需输入，缺任一个都不会报错，只会静默少构造前缀。ListTraceFiles 曾漏填
// TokenIndex，导致按 token 名称筛选时只生成旧前缀 traces/{id}/，新格式
// traces/{name}_{id}/ 下的轨迹全部查不到——而这段装配当时嵌在 handler 里，
// 没有测试能触及。收敛到一处后，装配契约可被直接测试锁住。
func resolveTraceQueryScope(f traceFilter) (traceFilter, []string, error) {
	tokenIndex, allowedTokenIDs, err := resolveTokenIndex(f)
	if err != nil {
		return f, nil, err
	}
	f.AllowedTokenIDs = allowedTokenIDs
	f.TokenIndex = tokenIndex
	return f, buildTraceListPrefixes(f), nil
}

// buildTraceListPrefixes 把过滤条件收敛成尽可能窄的 ListObjects 前缀集合。
// 单独成函数是为了让契约测试能走真实的查询侧构造路径，而不是在测试里复刻格式。
func buildTraceListPrefixes(f traceFilter) []string {
	// 受限调用者的 token 必须已通过 resolveTokenIndex 的归属校验才允许成为前缀，
	// 这里再确认一次，让本函数自身 fail-closed 而不依赖调用顺序。
	if f.RestrictToCaller && f.TokenID > 0 {
		if _, ok := f.AllowedTokenIDs[f.TokenID]; !ok {
			return nil
		}
	}

	// 时间区间够窄时把前缀收敛到具体日目录，否则退回 token 级递归列举。
	days := traceScopedDays(f)

	// token_id 给定时（含带 session_id 的场景）都收敛到 token 级或日级前缀：
	// 路径把日期编进了目录，而查询侧不知道会话创建于哪一天，
	// 没有日期区间时只能靠 ListObjects 递归列举该 token 下的全部日期再逐对象过滤。
	if f.TokenID > 0 {
		return tokenScopedPrefixes(f.TokenID, f.TokenIndex, days)
	}

	// 受限调用者必须逐 token 展开前缀，哪怕数量超过管理员的收敛阈值：
	// 退回 TraceObjectRoot 会让一次无过滤查询扫到全库用户的轨迹。
	if len(f.AllowedTokenIDs) > 0 && (f.RestrictToCaller || len(f.AllowedTokenIDs) <= 20) {
		// token 数与天数相乘会把前缀数放大到几百个，每个都要发一次
		// ListObjects。超预算就放弃按日收敛，退回 token 级递归列举。
		if len(days)*len(f.AllowedTokenIDs) > traceDayPrefixBudget {
			days = nil
		}

		// 按 token id 升序输出，保证前缀顺序稳定；单个 token 内部的顺序
		// 由 tokenScopedPrefixes 决定（日目录从新到旧），不能被整体重排打乱，
		// 否则 listTracesFromOSS 的 maxFiles 预算会先被最老的一天吃掉。
		ids := make([]int, 0, len(f.AllowedTokenIDs))
		for id := range f.AllowedTokenIDs {
			ids = append(ids, id)
		}
		sort.Ints(ids)

		prefixes := make([]string, 0, len(ids)*2)
		for _, id := range ids {
			prefixes = append(prefixes, tokenScopedPrefixes(id, f.TokenIndex, days)...)
		}
		return prefixes
	}

	if f.RestrictToCaller {
		return nil
	}

	// 管理员无过滤查询：返回根前缀扫描全库。根前缀同时覆盖新旧两种布局，
	// 不需要额外补旧前缀。
	return []string{common.TraceObjectRoot}
}

// tokenScopedPrefixes 返回单个 token 的 ListObjects 前缀集合。
//
// days 非空时收敛到具体日目录（外加同月的月粒度历史前缀），否则退回
// token 级前缀让 ListObjects 递归整个 token 目录。
//
// token 在索引中就必须构造带名称的前缀，名称为空也不例外：写入侧的
// sanitizeTokenName 会把空名称落到 "unnamed"，跳过它会让这批轨迹查不到。
// 只有 token 完全不在索引里（已从数据库删除）才无从构造，此时仅靠旧前缀兜底。
//
// TODO(migration): 旧前缀与月粒度前缀都是过渡期兼容。历史数据人工迁移完成后，
// 删除 legacy 与 monthly 追加逻辑。
func tokenScopedPrefixes(tokenID int, index map[int]tokenMeta, days []time.Time) []string {
	prefixes := make([]string, 0, len(days)+3)
	if meta, ok := index[tokenID]; ok {
		if len(days) == 0 {
			prefixes = append(prefixes, common.TraceTokenObjectPrefix(tokenID, meta.Name))
		} else {
			for _, day := range days {
				prefixes = append(prefixes, common.TraceDayObjectPrefix(tokenID, meta.Name, day))
			}
			// TODO(migration): 月粒度历史对象直接挂在月目录下，日前缀命中不到它们。
			for _, month := range traceDistinctMonths(days) {
				prefixes = append(prefixes, common.TraceMonthlySessionObjectPrefix(tokenID, meta.Name, month))
			}
		}
	}
	// TODO(migration): 迁移完成后删除这一行。
	// 最早的旧对象路径不含任何日期信息，无法按日收敛，只能整体列举。
	prefixes = append(prefixes, common.TraceTokenObjectPrefixLegacy(tokenID))
	return prefixes
}

// 日前缀收敛的约束。
//
// 收敛的前提是路径日期与筛选口径能对上，而两者并不同源：区间筛的是对象的
// LastModified（归档时刻），路径日期取的是该批记录里最早的时间戳。会话要
// 静默 TRACE_SESSION_TIMEOUT 才归档，两者因此天然错位，必须靠 lookback 补齐。
const (
	// traceDayPrefixMaxSpan 是日前缀集合的天数上限。
	// 它同时决定收敛只对多窄的区间生效：lookback + lookahead 已占去 8 天，
	// 实际可收敛的查询区间是 1-2 天，也就是「下载今天/昨天的轨迹」这个高频场景。
	// 更宽的区间退回 token 级递归列举 —— 那时逐日发请求也不再划算。
	traceDayPrefixMaxSpan = 10
	// traceDayPrefixBudget 限制「token 数 × 天数」展开出的日前缀总量。
	// 多 token 场景（非管理员逐 token 展开）下两者会相乘放大，
	// 每个前缀都要一次 ListObjects。
	traceDayPrefixBudget = 40
	// traceDayPrefixLookback 是日前缀集合向更早方向的补偿天数。
	//
	// 覆盖两种错位：跨零点归档（路径是昨天、归档在今天），以及持续活跃
	// 数日的会话 —— 它一直不静默就一直不归档，整批记录最终落进批次起始
	// 那天的目录，而归档时刻在多天之后。
	//
	// 已知残余限制：连续活跃超过 7 天（期间无 30 分钟以上间隔）的会话，
	// 其文件的路径日期会早于 lookback 范围，按「今天」这类窄区间查询时
	// 列举不到，需要放宽时间区间（超过 maxSpan 即退回 token 级列举，
	// 那条路径不受此限）。
	traceDayPrefixLookback = 7
	// traceDayPrefixLookahead 给时钟/时区偏差留一天余量。
	traceDayPrefixLookahead = 1
)

// traceScopedDays 把时间区间换算成需要列举的日目录集合（按日期倒序）。
//
// 返回 nil 表示无法收敛，调用方应退回 token 级前缀。倒序是为了让
// listTracesFromOSS 的 maxFiles 预算优先花在更近的日期上。
func traceScopedDays(f traceFilter) []time.Time {
	// 缺开始时间就没有下界，硬要收敛只能从纪元开始枚举。
	if f.StartTime <= 0 {
		return nil
	}
	end := time.Now()
	if f.EndTime > 0 {
		end = time.Unix(f.EndTime, 0)
	}

	// 日期按本地时区计算：写入侧的时间戳带 API 实例的本地偏移，
	// parseTimeQuery 解析日期串同样用 time.Local，三者必须一致。
	first := startOfLocalDay(time.Unix(f.StartTime, 0)).AddDate(0, 0, -traceDayPrefixLookback)
	last := startOfLocalDay(end).AddDate(0, 0, traceDayPrefixLookahead)
	if last.Before(first) {
		return nil
	}

	days := make([]time.Time, 0, traceDayPrefixMaxSpan)
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		if len(days) >= traceDayPrefixMaxSpan {
			return nil
		}
		days = append(days, day)
	}
	return days
}

func startOfLocalDay(t time.Time) time.Time {
	local := t.In(time.Local)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
}

// traceDistinctMonths 取日期集合覆盖的月份（去重，保持入参顺序）。
// TODO(migration): 只服务月粒度历史前缀，迁移完成后删除。
func traceDistinctMonths(days []time.Time) []time.Time {
	months := make([]time.Time, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, day := range days {
		key := day.Format("200601")
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		months = append(months, day)
	}
	return months
}

func listTracesFromOSS(f traceFilter) ([]map[string]interface{}, error) {
	if ossBucketCache == nil {
		return nil, fmt.Errorf("OSS not ready")
	}

	prefixes := buildTraceListPrefixes(f)

	out := make([]map[string]interface{}, 0, f.Limit)
	seenFiles := 0
	const maxFiles = 50

	// 新旧路径共存期同一会话会被两个前缀各命中一次，读两遍会让记录翻倍。
	// TODO(migration): 迁移完成并清理旧文件后可删除去重逻辑
	seenSessions := make(map[string]struct{})

	for _, prefix := range prefixes {
		marker := ""
		for seenFiles < maxFiles && len(out) < f.Limit*2 {
			lsRes, err := ossBucketCache.ListObjects(oss.Prefix(prefix), oss.Marker(marker), oss.MaxKeys(50))
			if err != nil {
				return out, err
			}
			objs := lsRes.Objects
			sort.Slice(objs, func(i, j int) bool { return objs[i].Key > objs[j].Key })

			for _, object := range objs {
				if !strings.HasSuffix(object.Key, ".jsonl") {
					continue
				}
				// TODO(migration): 去重仅为新旧路径共存服务。
				// 带日期分层的对象一律保留（跨天/跨月拆分的多个对象都是有效数据）；
				// 只有最早的无分层旧对象在同会话已有新对象时才跳过。
				if parsed, err := parseTraceObjectKey(object.Key); err == nil {
					dedupeKey := fmt.Sprintf("%d/%s", parsed.TokenID, parsed.SessionID)
					if isLegacyTraceObjectKey(object.Key) {
						if _, migrated := seenSessions[dedupeKey]; migrated {
							continue
						}
					}
					seenSessions[dedupeKey] = struct{}{}
				}
				seenFiles++
				recs, err := readTracesWithRange(object.Key, f.Limit)
				if err != nil {
					continue
				}
				for _, rec := range recs {
					if matchTraceFilter(rec, f) {
						// 回传源对象键：前端拼不出新路径（不知道 token 名称与月份），
						// 下载必须复用后端列举时确定的真实键。
						rec["object_key"] = object.Key
						out = append(out, rec)
					}
				}
				if seenFiles >= maxFiles || len(out) >= f.Limit*2 {
					break
				}
			}
			if !lsRes.IsTruncated {
				break
			}
			marker = lsRes.NextMarker
		}
	}
	return out, nil
}

func matchTraceFilter(rec map[string]interface{}, f traceFilter) bool {
	tid := toInt(rec["token_id"])
	if f.TokenID > 0 && tid != f.TokenID {
		return false
	}
	if f.AllowedTokenIDs != nil && len(f.AllowedTokenIDs) > 0 {
		if _, ok := f.AllowedTokenIDs[tid]; !ok {
			return false
		}
	}
	if f.SessionID != "" {
		sid, _ := rec["session_id"].(string)
		if !strings.Contains(sid, f.SessionID) {
			return false
		}
	}
	ts := traceTimestamp(rec)
	if f.StartTime > 0 && ts > 0 && ts < f.StartTime {
		return false
	}
	if f.EndTime > 0 && ts > 0 && ts > f.EndTime {
		return false
	}
	return true
}

func traceTimestamp(rec map[string]interface{}) int64 {
	switch v := rec["timestamp"].(type) {
	case float64:
		if v > 1e12 {
			return int64(v / 1000)
		}
		return int64(v)
	case int64:
		if v > 1e12 {
			return v / 1000
		}
		return v
	case int:
		if v > 1e12 {
			return int64(v / 1000)
		}
		return int64(v)
	case string:
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t.Unix()
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			if n > 1e12 {
				return n / 1000
			}
			return n
		}
	}
	return 0
}

func parseTraceLimit(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 100
	}
	if n > 1000 {
		return 1000
	}
	return n
}

func parseOptionalInt(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func parseTimeQuery(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 {
			return n / 1000
		}
		return n
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func ensureOSSClient() error {
	ossClientMutex.Lock()
	defer ossClientMutex.Unlock()

	if ossClientCache != nil && ossBucketCache != nil {
		return nil
	}

	cfg := common.GetTraceOSSConfig()
	if cfg.Endpoint == "" || cfg.AccessKeyID == "" {
		return errTraceOSSNotConfigured
	}

	client, err := oss.New(cfg.Endpoint, cfg.AccessKeyID, cfg.AccessKeySecret)
	if err != nil {
		return fmt.Errorf("failed to create OSS client: %w", err)
	}

	bucket, err := client.Bucket(cfg.BucketName)
	if err != nil {
		return fmt.Errorf("failed to get OSS bucket: %w", err)
	}

	ossClientCache = client
	ossBucketCache = bucket
	return nil
}

func readTracesWithRange(ossPath string, limit int) ([]map[string]interface{}, error) {
	maxBytes := common.GetTraceReadMaxBytes()

	body, err := ossBucketCache.GetObject(ossPath, oss.NormalizedRange(fmt.Sprintf("-%d", maxBytes)))
	if err == nil {
		defer body.Close()
		return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, true)
	}

	body, err = ossBucketCache.GetObject(ossPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read OSS object: %w", err)
	}
	defer body.Close()

	return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, false)
}

func scanTraceJSONL(r io.Reader, limit int, skipFirstLine bool) ([]map[string]interface{}, error) {
	maxBytes := common.GetTraceReadMaxBytes()

	var traces []map[string]interface{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), int(maxBytes))

	if skipFirstLine {
		scanner.Scan()
	}

	for scanner.Scan() && len(traces) < limit {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var trace map[string]interface{}
		if err := common.Unmarshal(line, &trace); err != nil {
			common.SysError(fmt.Sprintf("Failed to parse trace line: %v", err))
			continue
		}
		traces = append(traces, trace)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan JSONL: %w", err)
	}
	return traces, nil
}

func toInt(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	case float32:
		return int(n)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	default:
		return 0
	}
}

// ---- Task 4: OSS 文件列表接口 ----

type TraceFileInfo struct {
	Name      string `json:"name"`
	FullPath  string `json:"full_path"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
	SessionID string `json:"session_id"`
	TokenID   int    `json:"token_id"`
	// DatePartition 是对象所在的日期目录（日粒度 "2006-01-02"，月粒度历史对象
	// 为 "2006-01"，最早的无分层对象为空）。前端据此按天分组展示，
	// 不用再从 created_at（对象最后修改时间）反推归属日。
	DatePartition string `json:"date_partition,omitempty"`
	DownloadURL   string `json:"download_url"`
}

// parseTraceFileFilter 从 Gin Context 解析会话轨迹文件列表的筛选条件。
//
// 本函数抽取的直接原因是：时间区间筛选曾完全失效（前端传了参数后端不解析），
// 测试如果不能独立调用解析逻辑验证参数确实被读取，就会写出「断言自己重复
// 解析的结果」这种假测试，修了 bug 仍测不出来。
func parseTraceFileFilter(c *gin.Context) traceFilter {
	tokenIDStr := c.Query("token_id")
	sessionID := strings.TrimSpace(c.Query("session_id"))
	tokenName := strings.TrimSpace(c.Query("token_name"))
	tokenKey := strings.TrimSpace(c.Query("token_key"))
	// 时间区间与 ListTraces 共用 parseTimeQuery，接受秒/毫秒时间戳与常见日期布局。
	startTime := parseTimeQuery(c.Query("start_time"))
	endTime := parseTimeQuery(c.Query("end_time"))

	var tokenID int
	if tokenIDStr != "" {
		tokenID, _ = strconv.Atoi(tokenIDStr)
	}

	// 授权检查（复用 traceCallerScope）
	callerUserID := c.GetInt("id")
	role := c.GetInt("role")
	restrictToCaller := role < common.RoleAdminUser

	return traceFilter{
		TokenID:          tokenID,
		TokenName:        tokenName,
		TokenKey:         tokenKey,
		SessionID:        sessionID,
		StartTime:        startTime,
		EndTime:          endTime,
		CallerUserID:     callerUserID,
		RestrictToCaller: restrictToCaller,
	}
}

func ListTraceFiles(c *gin.Context) {
	if !traceQueryAllowed(c) {
		return
	}
	// 1. 解析参数（分页由前端本地切片完成，后端返回全量）
	filter := parseTraceFileFilter(c)

	// 2. OSS 可用性检查
	if err := ensureOSSClient(); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"source":  "none",
			"message": "OSS not configured",
			"data": gin.H{
				"files": []TraceFileInfo{},
				"total": 0,
			},
		})
		return
	}

	// 3. 解析 token 授权范围并构建前缀列表
	filter, prefixes, err := resolveTraceQueryScope(filter)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"source":  "none",
			"message": "Access denied",
			"data": gin.H{
				"files": []TraceFileInfo{},
				"total": 0,
			},
		})
		return
	}

	if len(prefixes) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"source":  "none",
			"data": gin.H{
				"files": []TraceFileInfo{},
				"total": 0,
			},
		})
		return
	}

	// 5. 全量列举文件（前端本地分页，需要完整集合来算总页数）
	// filter 整体透传：sessionID 只有在 token_id 同时给出时才被编进前缀，
	// 否则（如仅按名称筛选）必须在文件层面再过滤一次；时间区间前缀无法表达，
	// 只能逐对象比对 LastModified。
	files, err := listFilesFromOSS(prefixes, filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to list files: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"source":  "oss",
		"data": gin.H{
			"files": files,
			"total": len(files),
		},
	})
}

// traceFileListMaxKeys 是单次 ListObjects 的批量大小。
const traceFileListMaxKeys = 1000

// traceFileListMaxFiles 给全量列举兜一个上限，避免桶膨胀后把内存和响应体拖垮。
const traceFileListMaxFiles = 5000

// listFilesFromOSS 跨全部前缀列举轨迹文件，按创建时间倒序返回。
//
// 这里刻意做全量列举而非游标分页：前端（features/trace-query）按 limit 取一批后
// 本地渲染并自行算总条数，需要一次拿到完整集合。OSS 侧的 marker 只能单向前进，
// 无法支撑跳页，两者语义对不上。上限由 traceFileListMaxFiles 兜住。
//
// 早前的实现只取 prefixes[0]，导致非管理员按 token 展开多前缀时，
// 只有排序最小的那个 token 的文件可见，其余永久不可达。
//
// 时间区间按对象的 LastModified 判定，与返回给前端的 created_at 同源，
// 保证界面上「时间」筛选条件和展示的创建时间列语义一致。改用记录内的
// timestamp 会要求逐对象 GetObject，成本不可接受且与展示列对不上。
func listFilesFromOSS(prefixes []string, f traceFilter) ([]TraceFileInfo, error) {
	if ossClientCache == nil || ossBucketCache == nil {
		return nil, fmt.Errorf("OSS client not initialized")
	}

	files := []TraceFileInfo{}

	// 去重只针对「同一会话被迁移复制到新旧两处」，不能把跨月拆分的对象
	// 也当成重复：会话聊到跨月时后续记录本就该落进新月份目录，两个对象
	// 内容不同，都是有效数据。
	//
	// 因此键取 token+session，但仅在旧路径对象上生效——新路径对象一律保留。
	// TODO(migration): 迁移完成并清理旧文件后可删除去重逻辑
	seenSessions := make(map[string]struct{})

	for _, prefix := range prefixes {
		marker := ""
		for {
			lsRes, err := ossBucketCache.ListObjects(
				oss.Prefix(prefix),
				oss.Marker(marker),
				oss.MaxKeys(traceFileListMaxKeys),
			)
			if err != nil {
				return nil, err
			}

			for _, obj := range lsRes.Objects {
				// 目录占位对象与非轨迹文件直接跳过。
				if !strings.HasSuffix(obj.Key, ".jsonl") {
					continue
				}

				parsed, err := parseTraceObjectKey(obj.Key)
				if err != nil {
					continue
				}

				// TODO(migration): 去重仅为新旧路径共存服务。
				// 带日期分层的对象一律保留（跨天/跨月拆分的多个对象都是有效数据）；
				// 只有最早的无分层旧对象在同会话已有新对象时才跳过。
				dedupeKey := fmt.Sprintf("%d/%s", parsed.TokenID, parsed.SessionID)
				if isLegacyTraceObjectKey(obj.Key) {
					if _, migrated := seenSessions[dedupeKey]; migrated {
						continue
					}
				}

				// 受限调用者只能看到自己 token 下的文件。
				if f.RestrictToCaller {
					if _, allowed := f.AllowedTokenIDs[parsed.TokenID]; !allowed {
						continue
					}
				}

				// 前缀未编码 session 时（未指定 token_id）在此补过滤。
				if f.SessionID != "" && !strings.Contains(parsed.SessionID, f.SessionID) {
					continue
				}

				// 时间区间过滤必须发生在 append 之前：traceFileListMaxFiles
				// 约束的是命中数而非扫描数，否则大桶场景下会先被无关文件填满上限，
				// 让区间内更早的文件永久不可达。
				if !traceFileWithinTimeRange(obj.LastModified.Unix(), f) {
					continue
				}

				seenSessions[dedupeKey] = struct{}{}

				downloadURL, _ := ossBucketCache.SignURL(obj.Key, oss.HTTPGet, 3600)
				files = append(files, TraceFileInfo{
					Name:          filepath.Base(obj.Key),
					FullPath:      obj.Key,
					Size:          obj.Size,
					CreatedAt:     obj.LastModified.Local().Format("2006-01-02 15:04:05"),
					SessionID:     parsed.SessionID,
					TokenID:       parsed.TokenID,
					DatePartition: parsed.DatePartition,
					DownloadURL:   downloadURL,
				})
			}

			if !lsRes.IsTruncated || len(files) >= traceFileListMaxFiles {
				break
			}
			marker = lsRes.NextMarker
		}

		if len(files) >= traceFileListMaxFiles {
			break
		}
	}

	// 最新的会话排在前面，与使用日志的时间倒序习惯一致。
	sort.Slice(files, func(i, j int) bool {
		if files[i].CreatedAt != files[j].CreatedAt {
			return files[i].CreatedAt > files[j].CreatedAt
		}
		return files[i].FullPath < files[j].FullPath
	})

	return files, nil
}

// traceFileWithinTimeRange 判定某个轨迹文件的修改时间是否落在筛选区间内。
//
// 区间为闭区间，两端各自可缺省（0 表示不限）。这里与 matchTraceFilter 的
// 时间判定刻意不同：后者作用于记录内的 timestamp，且当 ts 为 0（记录缺时间戳）
// 时放行；对象存储的 LastModified 恒有值，一旦落在区间外就必须排除，
// 否则用户设定的区间会失效。
func traceFileWithinTimeRange(modifiedAt int64, f traceFilter) bool {
	if f.StartTime > 0 && modifiedAt < f.StartTime {
		return false
	}
	if f.EndTime > 0 && modifiedAt > f.EndTime {
		return false
	}
	return true
}

// isLegacyTraceObjectKey 判断对象键是否为最早的无日期分层格式。
// 当前格式 traces/{name}_{id}/{YYYYMM}/{DD}/session_{sid}.jsonl 为 5 段，
// 月粒度历史格式 traces/{name}_{id}/{YYYYMM}/session_{sid}.jsonl 为 4 段，
// 最早的旧格式 traces/{id}/session_{sid}.jsonl 为 3 段。
//
// TODO(migration): 历史数据人工迁移完成后删除。
func isLegacyTraceObjectKey(key string) bool {
	return len(strings.Split(key, "/")) == 3
}

// traceObjectKey 是对象键解析出的结构化信息。
type traceObjectKey struct {
	TokenID   int
	SessionID string
	// DatePartition 是路径里的日期分层，日粒度为 "2006-01-02"，
	// 月粒度历史对象为 "2006-01"，最早的无分层旧对象为空串。
	// 仅用于展示与按日归类，授权判定只依赖 TokenID。
	DatePartition string
}

// parseTraceObjectKey 从对象键还原 token_id、session_id 与日期分区。
//
// 键格式的唯一真相源是 common.TraceSessionObjectKey：
// traces/{tokenName}_{tokenID}/{YYYYMM}/{DD}/session_{sessionID}.jsonl。
// token 段的 id 是最后一个下划线之后的裸数字 —— 此处曾错误地要求 token_ 前缀，
// 导致所有真实键被判非法后跳过，文件列表恒为空。
// 由 TestParseTraceObjectKeyMatchesUploaderKey 锁住两侧一致。
//
// 日期段解析失败不算错误，只是留空 DatePartition：授权与去重都不依赖它，
// 因日期段畸形而拒绝一个 token 归属明确的对象，只会让历史数据凭空不可下载。
func parseTraceObjectKey(key string) (traceObjectKey, error) {
	parts := strings.Split(key, "/")
	if len(parts) < 3 {
		return traceObjectKey{}, fmt.Errorf("invalid key format: %s", key)
	}

	// parts[0] = "traces"
	// parts[1] = "{tokenName}_{tokenID}"（含日期分层）或 "{tokenID}"（最早旧格式）
	// 末段 = "session_{sessionID}.jsonl"
	// 中间段 = "{YYYYMM}" [+ "{DD}"]
	tokenDirPart := parts[1]

	// 新旧格式的差别只在 token 段有没有名称前缀：有下划线就取其后的数字。
	tokenIDPart := tokenDirPart
	if idx := strings.LastIndex(tokenDirPart, "_"); idx > 0 {
		tokenIDPart = tokenDirPart[idx+1:]
	}
	tokenID, err := strconv.Atoi(tokenIDPart)
	if err != nil {
		return traceObjectKey{}, fmt.Errorf("invalid token_id in key: %s", key)
	}

	fileName := parts[len(parts)-1]
	if !strings.HasSuffix(fileName, ".jsonl") {
		return traceObjectKey{}, fmt.Errorf("invalid file suffix in key: %s", key)
	}

	return traceObjectKey{
		TokenID:       tokenID,
		SessionID:     strings.TrimPrefix(strings.TrimSuffix(fileName, ".jsonl"), "session_"),
		DatePartition: traceKeyDatePartition(parts[2 : len(parts)-1]),
	}, nil
}

// traceKeyDatePartition 把对象键里的日期段拼成可读分区标识。
// segments 是 token 段与文件名之间的部分：日粒度为 ["YYYYMM", "DD"]，
// 月粒度为 ["YYYYMM"]，最早的旧格式为空。
func traceKeyDatePartition(segments []string) string {
	if len(segments) == 0 || len(segments[0]) != 6 {
		return ""
	}
	if _, err := strconv.Atoi(segments[0]); err != nil {
		return ""
	}
	month := segments[0][:4] + "-" + segments[0][4:]
	if len(segments) < 2 || len(segments[1]) != 2 {
		return month
	}
	if _, err := strconv.Atoi(segments[1]); err != nil {
		return month
	}
	return month + "-" + segments[1]
}

func DownloadTraceFile(c *gin.Context) {
	if !traceQueryAllowed(c) {
		return
	}
	filePath := strings.TrimSpace(c.Query("file"))
	if filePath == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "file parameter required",
		})
		return
	}

	// 1. 路径校验
	if !strings.HasPrefix(filePath, "traces/") || !strings.HasSuffix(filePath, ".jsonl") {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid file path",
		})
		return
	}

	// 2. 解析对象键提取 token_id
	parsed, err := parseTraceObjectKey(filePath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid object key format",
		})
		return
	}

	// 3. 授权检查
	callerUserID := c.GetInt("id")
	role := c.GetInt("role")
	restrictToCaller := role < common.RoleAdminUser

	if restrictToCaller {
		token, err := model.GetTokenById(parsed.TokenID)
		if err != nil || token == nil || token.UserId != callerUserID {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "You do not have permission to download this file",
			})
			return
		}
	}

	// 4. OSS 可用性检查
	if err := ensureOSSClient(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "OSS not configured",
		})
		return
	}

	// 5. 从 OSS 获取文件对象
	obj, err := ossBucketCache.GetObject(filePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to get file from OSS: %v", err),
		})
		return
	}
	defer obj.Close()

	// 6. 设置响应头强制浏览器下载（而非打开）
	fileName := filepath.Base(filePath)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Transfer-Encoding", "binary")

	// 7. 流式传输文件内容
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, obj); err != nil {
		common.SysError(fmt.Sprintf("Failed to stream trace file: %v", err))
	}
}
