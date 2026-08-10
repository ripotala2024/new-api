package controller

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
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

// GetTraces keeps path-style detail query for a single session.
// GET /api/traces/:token_id/:session_id?limit=N
func GetTraces(c *gin.Context) {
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
	if f.TokenID > 0 && f.SessionID != "" {
		return []string{common.TraceSessionObjectPrefix(f.TokenID, f.SessionID)}
	}
	if f.TokenID > 0 {
		return []string{common.TraceTokenObjectPrefix(f.TokenID)}
	}
	// 受限调用者必须逐 token 展开前缀，哪怕数量超过管理员的收敛阈值：
	// 退回 TraceObjectRoot 会让一次无过滤查询扫到全库用户的轨迹。
	if len(f.AllowedTokenIDs) > 0 && (f.RestrictToCaller || len(f.AllowedTokenIDs) <= 20) {
		prefixes := make([]string, 0, len(f.AllowedTokenIDs))
		for id := range f.AllowedTokenIDs {
			prefixes = append(prefixes, common.TraceTokenObjectPrefix(id))
		}
		sort.Strings(prefixes)
		return prefixes
	}
	if f.RestrictToCaller {
		return nil
	}
	return []string{common.TraceObjectRoot}
}

func listTracesFromOSS(f traceFilter) ([]map[string]interface{}, error) {
	if ossBucketCache == nil {
		return nil, fmt.Errorf("OSS not ready")
	}

	prefixes := buildTraceListPrefixes(f)

	out := make([]map[string]interface{}, 0, f.Limit)
	seenFiles := 0
	const maxFiles = 50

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
				seenFiles++
				recs, err := readTracesWithRange(object.Key, f.Limit)
				if err != nil {
					continue
				}
				for _, rec := range recs {
					if matchTraceFilter(rec, f) {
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
