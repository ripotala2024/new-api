package controller

import (
	"bufio"
	"context"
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

// ListTraces returns session traces for admin/console query.
// All filters are optional — empty query returns recent records.
// GET /api/traces?token_id=&token_name=&token_key=&session_id=&start_time=&end_time=&limit=
func ListTraces(c *gin.Context) {
	filter := traceFilter{
		TokenID:   parseOptionalInt(c.Query("token_id")),
		TokenName: strings.TrimSpace(c.Query("token_name")),
		TokenKey:  normalizeTokenKeyQuery(c.Query("token_key")),
		SessionID: strings.TrimSpace(c.Query("session_id")),
		StartTime: parseTimeQuery(c.Query("start_time")),
		EndTime:   parseTimeQuery(c.Query("end_time")),
		Limit:     parseTraceLimit(c.DefaultQuery("limit", "100")),
	}
	respondTraceList(c, filter)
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
	respondTraceList(c, traceFilter{
		TokenID:   tokenID,
		SessionID: sessionID,
		Limit:     parseTraceLimit(c.DefaultQuery("limit", "100")),
	})
}

func respondTraceList(c *gin.Context, filter traceFilter) {
	tokenIndex, matchedIDs, resolveErr := resolveTokenIndex(filter)
	if resolveErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": resolveErr.Error()})
		return
	}
	if (filter.TokenName != "" || filter.TokenKey != "") && len(matchedIDs) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"traces":  []map[string]interface{}{},
			"count":   0,
			"source":  "none",
		})
		return
	}
	if len(matchedIDs) > 0 {
		filter.AllowedTokenIDs = matchedIDs
	}

	var (
		traces []map[string]interface{}
		source = "redis"
	)

	redisTraces, _ := listTracesFromRedis(filter)
	traces = append(traces, redisTraces...)

	if err := ensureOSSClient(); err == nil {
		ossTraces, ossErr := listTracesFromOSS(filter)
		if ossErr != nil {
			// Without this the endpoint still answers 200 with an empty list,
			// making an unreadable bucket look like "no traces recorded".
			common.SysError(fmt.Sprintf("Failed to list traces from OSS: %v", ossErr))
		}
		if ossErr == nil && len(ossTraces) > 0 {
			traces = append(traces, ossTraces...)
			if len(redisTraces) == 0 {
				source = "oss"
			} else {
				source = "mixed"
			}
		}
	}

	traces = dedupTraces(traces)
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
		"success": true,
		"traces":  traces,
		"count":   len(traces),
		"source":  source,
	})
}

type traceFilter struct {
	TokenID         int
	TokenName       string
	TokenKey        string
	SessionID       string
	StartTime       int64 // unix seconds, 0 = no bound
	EndTime         int64
	Limit           int
	AllowedTokenIDs map[int]struct{}
}

type tokenMeta struct {
	Name string
	Key  string
}

func resolveTokenIndex(f traceFilter) (map[int]tokenMeta, map[int]struct{}, error) {
	index := make(map[int]tokenMeta)
	matched := make(map[int]struct{})

	// Direct id
	if f.TokenID > 0 {
		if t, err := model.GetTokenById(f.TokenID); err == nil && t != nil {
			index[t.Id] = tokenMeta{Name: t.Name, Key: t.Key}
			matched[t.Id] = struct{}{}
		} else {
			// still allow filter by id even if token deleted
			matched[f.TokenID] = struct{}{}
		}
	}

	needNameOrKey := f.TokenName != "" || f.TokenKey != ""
	if !needNameOrKey {
		return index, matched, nil
	}

	var tokens []model.Token
	q := model.DB.Model(&model.Token{})
	if f.TokenName != "" {
		q = q.Where("name LIKE ?", "%"+escapeLike(f.TokenName)+"%")
	}
	if f.TokenKey != "" {
		// key stored without sk- prefix in DB typically
		q = q.Where(model.GetKeyCol()+" LIKE ?", "%"+escapeLike(f.TokenKey)+"%")
	}
	if f.TokenID > 0 {
		q = q.Where("id = ?", f.TokenID)
	}
	if err := q.Limit(200).Find(&tokens).Error; err != nil {
		return index, matched, err
	}

	// If name/key search: reset matched to only DB hits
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

func listTracesFromRedis(f traceFilter) ([]map[string]interface{}, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return nil, fmt.Errorf("Redis not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Read from main queue
	vals, err := common.RDB.LRange(ctx, "trace:queue", 0, -1).Result()
	if err != nil {
		return nil, err
	}

	// Also read from any processing lists (records claimed by uploader but not
	// yet uploaded to OSS). Without this, traces are invisible between claim and
	// upload — the exact window that caused "empty traces" reports before.
	processingVals := scanProcessingLists(ctx)
	vals = append(vals, processingVals...)

	out := make([]map[string]interface{}, 0, min(f.Limit, len(vals)))
	for _, raw := range vals {
		var rec map[string]interface{}
		if err := common.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		if !matchTraceFilter(rec, f) {
			continue
		}
		out = append(out, rec)
		if len(out) >= f.Limit*2 { // over-fetch a bit before sort/dedup
			break
		}
	}
	return out, nil
}

// scanProcessingLists reads all trace:processing:* keys and returns their contents.
// These are records that the uploader has claimed but not yet uploaded to OSS.
func scanProcessingLists(ctx context.Context) []string {
	var allVals []string
	var cursor uint64

	for {
		keys, nextCursor, err := common.RDB.Scan(ctx, cursor, "trace:processing:*", 50).Result()
		if err != nil {
			break
		}
		for _, key := range keys {
			vals, err := common.RDB.LRange(ctx, key, 0, -1).Result()
			if err == nil {
				allVals = append(allVals, vals...)
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return allVals
}

func listTracesFromOSS(f traceFilter) ([]map[string]interface{}, error) {
	if ossBucketCache == nil {
		return nil, fmt.Errorf("OSS not ready")
	}

	// Build prefix candidates
	prefixes := []string{}
	if f.TokenID > 0 && f.SessionID != "" {
		prefixes = append(prefixes, fmt.Sprintf("traces/%d/%s/", f.TokenID, f.SessionID))
	} else if f.TokenID > 0 {
		prefixes = append(prefixes, fmt.Sprintf("traces/%d/", f.TokenID))
	} else if len(f.AllowedTokenIDs) > 0 && len(f.AllowedTokenIDs) <= 20 {
		for id := range f.AllowedTokenIDs {
			prefixes = append(prefixes, fmt.Sprintf("traces/%d/", id))
		}
	} else {
		prefixes = append(prefixes, "traces/")
	}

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
			// Newest files first roughly by key sort reverse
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
		// seconds or ms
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

func dedupTraces(in []map[string]interface{}) []map[string]interface{} {
	seen := make(map[string]struct{}, len(in))
	out := make([]map[string]interface{}, 0, len(in))
	for _, rec := range in {
		key, _ := rec["flow_id"].(string)
		if key == "" {
			key = fmt.Sprintf("%d|%v|%v", toInt(rec["token_id"]), rec["session_id"], rec["timestamp"])
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, rec)
	}
	return out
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

// parseTimeQuery accepts unix seconds or RFC3339 / "2006-01-02 15:04:05" / date-only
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
		return fmt.Errorf("OSS credentials not configured (set TRACE_OSS_* env vars)")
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

func findLatestTraceFile(tokenID int, sessionID string) (string, error) {
	prefix := fmt.Sprintf("traces/%d/%s/", tokenID, sessionID)

	marker := ""
	var latestFile string
	var latestTime string

	for {
		lsRes, err := ossBucketCache.ListObjects(oss.Prefix(prefix), oss.Marker(marker), oss.MaxKeys(100))
		if err != nil {
			return "", fmt.Errorf("failed to list OSS objects: %w", err)
		}

		for _, object := range lsRes.Objects {
			parts := strings.Split(object.Key, "/")
			if len(parts) < 4 {
				continue
			}
			filename := parts[len(parts)-1]
			if len(filename) >= 13 {
				dateHour := filename[:13]
				if dateHour > latestTime {
					latestTime = dateHour
					latestFile = object.Key
				}
			}
		}

		if !lsRes.IsTruncated {
			break
		}
		marker = lsRes.NextMarker
	}

	if latestFile == "" {
		return "", fmt.Errorf("no trace files found for token %d session %s", tokenID, sessionID)
	}
	return latestFile, nil
}

func readTracesWithRange(ossPath string, limit int) ([]map[string]interface{}, error) {
	// A single record holds the full request/response bodies and routinely runs
	// into the hundreds of KiB, so the cap must stay well above one record:
	// a byte-level cut lands mid-line and leaves the JSON unparseable.
	maxBytes := common.GetTraceReadMaxBytes()

	body, err := ossBucketCache.GetObject(ossPath, oss.Range(0, maxBytes-1))
	if err != nil {
		body, err = ossBucketCache.GetObject(ossPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read OSS object: %w", err)
		}
	}
	defer body.Close()

	return scanTraceJSONL(io.LimitReader(body, maxBytes), limit)
}

// scanTraceJSONL decodes one trace record per line, tolerating a partial
// trailing line left by the read cap.
func scanTraceJSONL(r io.Reader, limit int) ([]map[string]interface{}, error) {
	maxBytes := common.GetTraceReadMaxBytes()

	var traces []map[string]interface{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), int(maxBytes))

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
