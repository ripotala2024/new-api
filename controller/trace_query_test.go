package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTraceQuery_GetTraces_MissingParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestTraceQuery_GetTraces_InvalidTokenID(t *testing.T) {
	// 本用例测的是 token_id 路径参数校验，需要先穿过 traceQueryAllowed 闸门。
	setupTraceQueryTestDB(t)
	router := newTraceAuthzRouter(t, 1, common.RoleAdminUser)

	req := httptest.NewRequest("GET", "/api/traces/invalid/sess-abc", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["success"])
	assert.Contains(t, resp["message"], "Invalid token_id")
}

func setupTraceQueryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	// 填充 commonKeyCol 等列引用，否则 model.GetKeyCol() 返回空串、按 key 过滤会拼出非法 SQL。
	model.InitCol()
	// model.GetTokenById 命中后会异步回写 Redis；测试环境无 Redis 客户端会 panic。
	redisWas := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = redisWas })

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	require.NoError(t, db.AutoMigrate(&model.User{}))

	// traceQueryAllowed 是所有查询入口的前置闸门。下游用例要测的是 token 归属
	// 授权和路径校验，所以这里默认把全局开关和用户级开关都置为开启，让请求能
	// 落到被测层。需要验证闸门本身的用例请用 setupTraceGateTestDB。
	traceWas := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(traceWas) })

	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = nil
	})
	return db
}

// seedTraceEnabledUser 建一个 record_trace=true 的用户，让 traceQueryAllowed 放行。
// 下游授权用例只关心 token 归属，不关心用户级开关，因此统一按开启播种。
// 幂等：同一 userID 重复调用不报错，方便按子用例反复建 router。
func seedTraceEnabledUser(t *testing.T, userID, role int) {
	t.Helper()
	if model.DB == nil {
		return
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userID).Count(&count).Error)
	if count > 0 {
		return
	}
	require.NoError(t, model.DB.Create(&model.User{
		Id:       userID,
		Username: fmt.Sprintf("trace_user_%d", userID),
		Password: "unused",
		Role:     role,
		Setting:  `{"record_trace":true}`,
		// aff_code 上有唯一索引，留空会让第二个用户插入失败。
		AffCode: fmt.Sprintf("aff%d", userID),
	}).Error)
}

// resetTraceOSSClientCache 清掉包级 OSS 客户端缓存，否则同包内先建过客户端的
// 测试会让「未配置」分支走不到。
func resetTraceOSSClientCache(t *testing.T) {
	t.Helper()
	ossClientMutex.Lock()
	ossClientCache = nil
	ossBucketCache = nil
	ossClientMutex.Unlock()
}

func TestTraceQuery_GetTraces_OSSNotConfiguredReturnsEmptyListNotError(t *testing.T) {
	setupTraceQueryTestDB(t)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "")

	// 用管理员身份发起，让请求穿过授权检查落到存储分支，这里测的是存储未配置。
	router := newTraceAuthzRouter(t, 1, common.RoleAdminUser)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=10", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 未配置对象存储是有效部署状态，不能让轨迹页面崩成 500。
	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"])
	assert.Equal(t, float64(0), resp["count"])
	assert.Equal(t, "unconfigured", resp["source"])
	// 响应结构必须与正常路径一致，前端解析不能因分支不同而失败。
	assert.Equal(t, []interface{}{}, resp["traces"])
	assert.NotEmpty(t, resp["message"])
}

func TestTraceQuery_ResponseCarriesPendingArchiveHint(t *testing.T) {
	setupTraceQueryTestDB(t)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")

	router := newTraceAuthzRouter(t, 1, common.RoleAdminUser)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	// 纯 OSS 查询存在归档延迟，调用方必须能知道「查不到不等于没有」。
	assert.NotEmpty(t, resp["pending_hint"], "响应需携带未归档记录提示")
}

func TestTraceQuery_ParseTraceLimit(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"non-numeric falls back to default", "invalid", 100},
		{"empty falls back to default", "", 100},
		{"zero falls back to default", "0", 100},
		{"negative falls back to default", "-5", 100},
		{"in-range value is honoured", "42", 42},
		{"upper bound is honoured", "1000", 1000},
		{"above upper bound is clamped", "5000", 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, parseTraceLimit(tc.in))
		})
	}
}

func TestScanTraceJSONL_RecordLargerThanOldCap(t *testing.T) {
	original := common.GetTraceReadMaxBytes()
	defer common.SetTraceReadMaxBytes(original)
	common.SetTraceReadMaxBytes(8 << 20)

	big := strings.Repeat("x", 300*1024)
	line, err := common.Marshal(map[string]interface{}{
		"token_id":   471,
		"session_id": "sess-big",
		"request":    map[string]interface{}{"prompt": big},
	})
	require.NoError(t, err)

	traces, err := scanTraceJSONL(bytes.NewReader(append(line, '\n')), 10, false)
	require.NoError(t, err)
	require.Len(t, traces, 1)
	assert.Equal(t, 471, toInt(traces[0]["token_id"]))
	assert.Equal(t, "sess-big", traces[0]["session_id"])
}

func TestScanTraceJSONL_SkipsTruncatedFirstLine(t *testing.T) {
	body := `session_id":"sess-a","flow_id":"f0"}` + "\n" +
		`{"flow_id":"f1","session_id":"sess-a"}` + "\n" +
		`{"flow_id":"f2","session_id":"sess-a"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, true)

	require.NoError(t, err)
	require.Len(t, traces, 2, "残缺首行必须丢弃，其余行完整保留")
	assert.Equal(t, "f1", traces[0]["flow_id"])
	assert.Equal(t, "f2", traces[1]["flow_id"])
}

func TestScanTraceJSONL_KeepsFirstLineWhenNotTruncated(t *testing.T) {
	body := `{"flow_id":"f1"}` + "\n" + `{"flow_id":"f2"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, false)

	require.NoError(t, err)
	require.Len(t, traces, 2, "全量读时首行是真实记录，不得丢弃")
	assert.Equal(t, "f1", traces[0]["flow_id"])
}

func TestScanTraceJSONL_RespectsLimitAfterSkipping(t *testing.T) {
	body := `truncated}` + "\n" +
		`{"flow_id":"f1"}` + "\n" +
		`{"flow_id":"f2"}` + "\n" +
		`{"flow_id":"f3"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 2, true)

	require.NoError(t, err)
	assert.Len(t, traces, 2, "limit 在跳过首行之后仍然生效")
}

// TestBuildOSSPrefixMatchesUploaderKey 锁住写入侧对象键与查询侧 ListObjects
// 前缀的跨侧契约。两侧都调真实生产代码：写入侧的键格式由
// common.TraceSessionObjectKey 提供（cmd/trace-uploader 的 buildSessionObjectKey
// 直接委托给它），查询侧的前缀由 buildTraceListPrefixes 构造。
// 任一侧改格式而另一侧没跟上，本测试即失败。
//
// 路径含日期目录，而查询侧不知道 sessionCreatedAt；无时间区间时只能用
// token 级前缀递归列举全部日期目录，再靠对象键里的 session_ID 过滤。
// 前缀集合还包含过渡期的旧前缀（见 TestBuildTraceListPrefixes_IncludesLegacyPrefix），
// 因此契约是「存在某个前缀命中写入侧的键」，不是「只有一个前缀」。
func TestBuildOSSPrefixMatchesUploaderKey(t *testing.T) {
	testTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		tokenID   int
		tokenName string
		sessionID string
	}{
		{"普通会话", 123, "test-token", "abc456"},
		{"UUID 会话", 7, "my-api-key", "866083c0-5036-4967-bf09-ddde403d2713"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uploaderKey := common.TraceSessionObjectKey(tc.tokenID, tc.tokenName, testTime, tc.sessionID)

			filter := traceFilter{
				TokenID:   tc.tokenID,
				SessionID: tc.sessionID,
				TokenIndex: map[int]tokenMeta{
					tc.tokenID: {Name: tc.tokenName, Key: "sk-test"},
				},
				AllowedTokenIDs: map[int]struct{}{tc.tokenID: {}},
			}
			prefixes := buildTraceListPrefixes(filter)
			require.NotEmpty(t, prefixes, "token+session 查询必须构造出前缀")

			matched := false
			for _, p := range prefixes {
				if strings.HasPrefix(uploaderKey, p) {
					matched = true
					break
				}
			}
			assert.True(t, matched,
				"uploader key %q 未被任何查询前缀命中: %v", uploaderKey, prefixes)
		})
	}
}

// TestBuildTracePrefixMatchesTokenScopedKeys 锁住只给 token_id 时的前缀
// 仍能命中该 token 下由写入侧产出的任意会话对象。
func TestBuildTracePrefixMatchesTokenScopedKeys(t *testing.T) {
	testTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)
	tokenName := "test-token"

	prefixes := buildTraceListPrefixes(traceFilter{
		TokenID: 123,
		TokenIndex: map[int]tokenMeta{
			123: {Name: tokenName, Key: "sk-test"},
		},
	})

	for _, sessionID := range []string{"abc456", "", "sess-with-dash"} {
		key := common.TraceSessionObjectKey(123, tokenName, testTime, sessionID)
		matched := false
		for _, p := range prefixes {
			if strings.HasPrefix(key, p) {
				matched = true
				break
			}
		}
		assert.True(t, matched, "uploader key %q 未被任何前缀命中: %v", key, prefixes)
	}
}

// TestBuildTraceListPrefixes_IncludesLegacyPrefix 锁住过渡期兼容：
// 按 token 查询必须同时列举新旧两种布局，否则未迁移的历史轨迹不可达。
//
// TODO(migration): 历史数据人工迁移完成后，本测试应随 legacy 分支一起删除。
func TestBuildTraceListPrefixes_IncludesLegacyPrefix(t *testing.T) {
	prefixes := buildTraceListPrefixes(traceFilter{
		TokenID: 123,
		TokenIndex: map[int]tokenMeta{
			123: {Name: "my-token", Key: "sk-test"},
		},
	})

	assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(123, "my-token"),
		"新前缀必须存在")
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefixLegacy(123),
		"旧前缀必须存在，否则未迁移数据查不到")
}

// TestBuildTraceListPrefixes_LegacyOnlyWhenTokenNameMissing 覆盖 token 已删除
// 但 OSS 仍有历史轨迹的场景：拿不到名称时只能靠旧前缀，不能返回空。
func TestBuildTraceListPrefixes_LegacyOnlyWhenTokenNameMissing(t *testing.T) {
	prefixes := buildTraceListPrefixes(traceFilter{
		TokenID:    999,
		TokenIndex: map[int]tokenMeta{}, // 名称缺失
	})

	require.Len(t, prefixes, 1, "名称缺失时只应有旧前缀")
	assert.Equal(t, common.TraceTokenObjectPrefixLegacy(999), prefixes[0])
}

// ---- 按日前缀收敛 ----

// TestTraceScopedDays_TodayRangeCoversLookback 锁住默认「今天」区间展开出的
// 日期集合：必须含今天与明天（时钟余量），并向前补足 lookback 天，
// 否则跨零点归档的会话（路径日期是昨天）会查不到。
func TestTraceScopedDays_TodayRangeCoversLookback(t *testing.T) {
	now := time.Now()
	days := traceScopedDays(traceFilter{
		StartTime: startOfLocalDay(now).Unix(),
		EndTime:   now.Unix(),
	})

	require.NotEmpty(t, days, "有开始时间就必须能收敛到日目录")

	got := make(map[string]bool, len(days))
	for _, d := range days {
		got[d.Format("2006-01-02")] = true
	}
	for offset := -traceDayPrefixLookback; offset <= traceDayPrefixLookahead; offset++ {
		want := startOfLocalDay(now).AddDate(0, 0, offset).Format("2006-01-02")
		assert.True(t, got[want], "日期集合缺少 %s，实际: %v", want, got)
	}

	// 倒序保证 listTracesFromOSS 的扫描预算优先花在更近的日期上。
	for i := 1; i < len(days); i++ {
		assert.True(t, days[i].Before(days[i-1]), "日期必须按倒序排列: %v", days)
	}
}

// TestTraceScopedDays_NoStartTimeFallsBack 覆盖无下界的情况：
// 不给 start_time 就没法枚举日期，必须退回 token 级递归列举而不是从纪元枚举。
func TestTraceScopedDays_NoStartTimeFallsBack(t *testing.T) {
	assert.Nil(t, traceScopedDays(traceFilter{EndTime: time.Now().Unix()}))
}

// TestTraceScopedDays_WideRangeFallsBack 覆盖跨度过大的情况：
// 几十个日前缀各发一次 ListObjects 比一次递归列举更慢，超阈值就放弃收敛。
func TestTraceScopedDays_WideRangeFallsBack(t *testing.T) {
	now := time.Now()
	assert.Nil(t, traceScopedDays(traceFilter{
		StartTime: now.AddDate(0, 0, -90).Unix(),
		EndTime:   now.Unix(),
	}), "90 天跨度必须退回 token 级列举")
}

// TestBuildTraceListPrefixes_DayScopedIncludesMonthlyAndLegacy 锁住按日收敛时
// 三种布局的前缀都在：日目录（当前）、同月的月粒度历史、无分层旧对象。
// 只加日前缀会让历史数据整体不可见。
func TestBuildTraceListPrefixes_DayScopedIncludesMonthlyAndLegacy(t *testing.T) {
	const tokenID = 123
	const tokenName = "my-token"
	now := time.Now()

	prefixes := buildTraceListPrefixes(traceFilter{
		TokenID:    tokenID,
		StartTime:  startOfLocalDay(now).Unix(),
		EndTime:    now.Unix(),
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-test"}},
	})

	assert.Contains(t, prefixes, common.TraceDayObjectPrefix(tokenID, tokenName, now),
		"当天的日前缀必须存在")
	assert.Contains(t, prefixes, common.TraceMonthlySessionObjectPrefix(tokenID, tokenName, now),
		"同月的月粒度历史前缀必须存在")
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefixLegacy(tokenID),
		"无分层旧对象没有日期信息，只能整体列举")
	assert.NotContains(t, prefixes, common.TraceTokenObjectPrefix(tokenID, tokenName),
		"有区间时不该再退回 token 级递归列举")
}

// TestBuildTraceListPrefixes_ManyTokensDropDayScoping 锁住前缀预算：
// token 数 × 天数会把前缀放大到几百个，每个都要一次 ListObjects。
// 超预算时必须退回 token 级前缀，而不是硬发那么多请求。
func TestBuildTraceListPrefixes_ManyTokensDropDayScoping(t *testing.T) {
	now := time.Now()
	f := callerScope(traceOwnerUserID, false)
	f.StartTime = startOfLocalDay(now).Unix()
	f.EndTime = now.Unix()
	f.AllowedTokenIDs = make(map[int]struct{}, 30)
	f.TokenIndex = make(map[int]tokenMeta, 30)
	for id := 1; id <= 30; id++ {
		f.AllowedTokenIDs[id] = struct{}{}
		f.TokenIndex[id] = tokenMeta{Name: fmt.Sprintf("token-%d", id), Key: "sk-test"}
	}

	prefixes := buildTraceListPrefixes(f)

	assert.NotContains(t, prefixes, common.TraceObjectRoot, "绝不能退化成扫全库")
	for id := 1; id <= 30; id++ {
		assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(id, fmt.Sprintf("token-%d", id)),
			"超预算时应退回 token %d 的 token 级前缀", id)
	}
}

// TestBuildTraceListPrefixes_SingleTokenKeepsDayScopingWithRange 与上一个用例
// 互为边界：单 token 时天数不会被放大，按日收敛必须真的生效。
func TestBuildTraceListPrefixes_SingleTokenKeepsDayScopingWithRange(t *testing.T) {
	const tokenID = 55
	const tokenName = "solo-token"
	now := time.Now()

	f := callerScope(traceOwnerUserID, false)
	f.StartTime = startOfLocalDay(now).Unix()
	f.EndTime = now.Unix()
	f.AllowedTokenIDs = map[int]struct{}{tokenID: {}}
	f.TokenIndex = map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-test"}}

	prefixes := buildTraceListPrefixes(f)

	assert.Contains(t, prefixes, common.TraceDayObjectPrefix(tokenID, tokenName, now))
	assert.NotContains(t, prefixes, common.TraceTokenObjectPrefix(tokenID, tokenName))
}

// TestLegacyPrefixDoesNotBleedIntoAdjacentTokenIDs 锁住尾斜杠的作用：
// traces/12/ 不得命中 traces/123/ 的对象，否则会跨 token 泄漏轨迹。
func TestLegacyPrefixDoesNotBleedIntoAdjacentTokenIDs(t *testing.T) {
	prefix12 := common.TraceTokenObjectPrefixLegacy(12)
	key123 := common.TraceSessionObjectKeyLegacy(123, "sess-a")

	assert.False(t, strings.HasPrefix(key123, prefix12),
		"token 12 的前缀 %q 不得命中 token 123 的对象 %q", prefix12, key123)
}

// ---- 授权隔离 ----

const (
	traceOwnerUserID     = 41
	traceAttackerUserID  = 42
	traceOwnerTokenID    = 901
	traceAttackerTokenID = 902
)

// seedTraceAuthzTokens 建两个不同用户各自的 token，用于越权断言。
func seedTraceAuthzTokens(t *testing.T, db *gorm.DB) {
	t.Helper()
	tokens := []model.Token{
		{Id: traceOwnerTokenID, UserId: traceOwnerUserID, Name: "owner-secret-token", Key: "ownerkey0000000000000000000000aa"},
		{Id: traceAttackerTokenID, UserId: traceAttackerUserID, Name: "attacker-token", Key: "attackerkey00000000000000000000bb"},
	}
	require.NoError(t, db.Create(&tokens).Error)
}

// callerScope 构造某个用户身份下的过滤器骨架，避免每个用例重复设置授权字段。
func callerScope(userID int, admin bool) traceFilter {
	return traceFilter{Limit: 100, CallerUserID: userID, RestrictToCaller: !admin}
}

// TestResolveTokenIndex_RejectsOtherUsersTokenID 覆盖泄漏路径 1：
// 非管理员直接传别人的 token_id。
func TestResolveTokenIndex_RejectsOtherUsersTokenID(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)

	f := callerScope(traceAttackerUserID, false)
	f.TokenID = traceOwnerTokenID

	_, matched, err := resolveTokenIndex(f)

	require.ErrorIs(t, err, errTraceTokenForbidden, "非管理员传别人的 token_id 必须被拒")
	assert.Empty(t, matched, "被拒的 token 不得进入可读集合")
	assert.Empty(t, buildTraceListPrefixes(f), "被拒的 token 不得构造出任何 ListObjects 前缀")
}

// TestResolveTokenIndex_RejectsUnknownTokenIDForNonAdmin 覆盖 GetTokenById
// 查不到就放行的缺口：无法证明归属时非管理员必须被拒。
func TestResolveTokenIndex_RejectsUnknownTokenIDForNonAdmin(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)

	f := callerScope(traceAttackerUserID, false)
	f.TokenID = 999999

	_, matched, err := resolveTokenIndex(f)

	require.ErrorIs(t, err, errTraceTokenForbidden, "token 不存在时不得因查询失败而放行")
	assert.Empty(t, matched)
}

// TestResolveTokenIndex_NonAdminEmptyFilterScopesToOwnTokens 覆盖泄漏路径 3：
// 不传任何过滤条件时范围必须收敛到本人 token，绝不落到 traces/ 根前缀。
func TestResolveTokenIndex_NonAdminEmptyFilterScopesToOwnTokens(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)
	extra := model.Token{Id: 903, UserId: traceOwnerUserID, Name: "owner-second", Key: "ownerkey1111111111111111111111cc"}
	require.NoError(t, db.Create(&extra).Error)

	f := callerScope(traceOwnerUserID, false)

	tokenIndex, matched, err := resolveTokenIndex(f)
	require.NoError(t, err)
	require.Equal(t, map[int]struct{}{traceOwnerTokenID: {}, 903: {}}, matched,
		"空过滤应收敛到调用者名下全部 token")

	f.AllowedTokenIDs = matched
	f.TokenIndex = tokenIndex
	prefixes := buildTraceListPrefixes(f)
	assert.NotContains(t, prefixes, common.TraceObjectRoot, "非管理员空过滤绝不能落到全局根前缀")

	// 两个 token 的新前缀都必须在；旧前缀由过渡期兼容附加（见
	// TestBuildTraceListPrefixes_IncludesLegacyPrefix），此处只锁「本人 token 全覆盖」。
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(traceOwnerTokenID, tokenIndex[traceOwnerTokenID].Name))
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(903, tokenIndex[903].Name))

	// 每个前缀都必须归属于本人 token，不得出现第三方 token 的前缀。
	for _, p := range prefixes {
		assert.True(t,
			strings.Contains(p, strconv.Itoa(traceOwnerTokenID)) || strings.Contains(p, "903"),
			"前缀 %q 不属于调用者名下任何 token", p)
	}
}

// TestBuildTraceListPrefixes_NonAdminWithoutTokensYieldsNoPrefix 锁住无 token
// 用户的兜底：宁可查不到，也不能退化成扫全库。
func TestBuildTraceListPrefixes_NonAdminWithoutTokensYieldsNoPrefix(t *testing.T) {
	assert.Empty(t, buildTraceListPrefixes(callerScope(traceAttackerUserID, false)),
		"名下无 token 的非管理员不得拿到任何前缀")
}

// TestBuildTraceListPrefixes_NonAdminManyTokensStillScoped 锁住超过管理员收敛
// 阈值（20）时非管理员仍逐 token 展开，而不是退回 traces/。
func TestBuildTraceListPrefixes_NonAdminManyTokensStillScoped(t *testing.T) {
	f := callerScope(traceOwnerUserID, false)
	f.AllowedTokenIDs = make(map[int]struct{}, 25)
	f.TokenIndex = make(map[int]tokenMeta, 25)
	for id := 1; id <= 25; id++ {
		f.AllowedTokenIDs[id] = struct{}{}
		f.TokenIndex[id] = tokenMeta{Name: fmt.Sprintf("token-%d", id), Key: "sk-test"}
	}

	prefixes := buildTraceListPrefixes(f)

	// 25 个 token 各自展开新旧两个前缀。数量本身不是契约，
	// 契约是「逐 token 展开」且「绝不退回全局根前缀」。
	assert.NotContains(t, prefixes, common.TraceObjectRoot)
	for id := 1; id <= 25; id++ {
		assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(id, fmt.Sprintf("token-%d", id)),
			"token %d 的新前缀缺失", id)
	}
}

// TestResolveTokenIndex_NonAdminNameAndKeyMatchOnlyOwnTokens 覆盖泄漏路径 2：
// token_name / token_key 模糊匹配不得跨用户命中。
func TestResolveTokenIndex_NonAdminNameAndKeyMatchOnlyOwnTokens(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)

	cases := []struct {
		name  string
		apply func(*traceFilter)
	}{
		{"按名字匹配别人的 token", func(f *traceFilter) { f.TokenName = "owner-secret" }},
		{"按 key 匹配别人的 token", func(f *traceFilter) { f.TokenKey = "ownerkey" }},
		{"空 name 通配全库", func(f *traceFilter) { f.TokenName = "token" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := callerScope(traceAttackerUserID, false)
			tc.apply(&f)

			index, matched, err := resolveTokenIndex(f)
			require.NoError(t, err)

			assert.NotContains(t, matched, traceOwnerTokenID, "不得匹配到别人的 token")
			assert.NotContains(t, index, traceOwnerTokenID, "别人的 token 元数据不得进入索引")
			for id := range matched {
				assert.Equal(t, traceAttackerTokenID, id, "匹配结果只能是调用者本人的 token")
			}
		})
	}
}

// TestResolveTokenIndex_AdminBypassesUserScope 覆盖豁免：管理员传任意
// token_id 仍可查，且空过滤保持全局范围。
func TestResolveTokenIndex_AdminBypassesUserScope(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)

	f := callerScope(traceAttackerUserID, true)
	f.TokenID = traceOwnerTokenID

	index, matched, err := resolveTokenIndex(f)
	require.NoError(t, err)
	assert.Contains(t, matched, traceOwnerTokenID, "管理员应能查到任意 token 的轨迹")
	assert.Equal(t, "owner-secret-token", index[traceOwnerTokenID].Name)

	f.AllowedTokenIDs = matched
	f.TokenIndex = index
	adminPrefixes := buildTraceListPrefixes(f)
	assert.Contains(t, adminPrefixes,
		common.TraceTokenObjectPrefix(traceOwnerTokenID, index[traceOwnerTokenID].Name),
		"管理员按 token_id 查询应命中该 token 的新前缀")

	adminEmpty := callerScope(traceAttackerUserID, true)
	assert.Equal(t, []string{common.TraceObjectRoot}, buildTraceListPrefixes(adminEmpty),
		"管理员空过滤保持现有全局行为")
}

// newTraceAuthzRouter 挂真实 handler，并按 middleware/auth.go 的约定注入
// 调用者身份，验证 HTTP 层确实读取了 role/id。
func newTraceAuthzRouter(t *testing.T, userID, role int) *gin.Engine {
	t.Helper()
	seedTraceEnabledUser(t, userID, role)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set("role", role)
	})
	router.GET("/api/traces", ListTraces)
	router.GET("/api/traces/:token_id/:session_id", GetTraces)
	router.GET("/api/traces/download", DownloadTraceFile)
	return router
}

func traceResponseSource(t *testing.T, router *gin.Engine, path string) map[string]interface{} {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

// TestTraceQuery_HTTPAuthzShortCircuitsBeforeStorage 端到端锁住授权在触达对象
// 存储之前生效：越权请求返回 source=none（未查存储），合法请求才会走到存储层
// （此处未配置 OSS，故为 unconfigured）。
func TestTraceQuery_HTTPAuthzShortCircuitsBeforeStorage(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")

	cases := []struct {
		name       string
		userID     int
		role       int
		path       string
		wantSource string
	}{
		{"非管理员读别人 token 的会话详情", traceAttackerUserID, common.RoleCommonUser,
			"/api/traces/901/sess-abc", "none"},
		{"非管理员按别人 token_id 列表查询", traceAttackerUserID, common.RoleCommonUser,
			"/api/traces?token_id=901", "none"},
		{"非管理员按别人 token_name 模糊查询", traceAttackerUserID, common.RoleCommonUser,
			"/api/traces?token_name=owner-secret", "none"},
		{"非管理员读自己的 token", traceAttackerUserID, common.RoleCommonUser,
			"/api/traces/902/sess-abc", "unconfigured"},
		{"非管理员空过滤（名下有 token）", traceAttackerUserID, common.RoleCommonUser,
			"/api/traces", "unconfigured"},
		{"管理员读任意 token", traceAttackerUserID, common.RoleAdminUser,
			"/api/traces/901/sess-abc", "unconfigured"},
		{"管理员空过滤", traceAttackerUserID, common.RoleAdminUser,
			"/api/traces", "unconfigured"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := traceResponseSource(t, newTraceAuthzRouter(t, tc.userID, tc.role), tc.path)

			assert.Equal(t, tc.wantSource, resp["source"])
			if tc.wantSource == "none" {
				assert.Equal(t, float64(0), resp["count"])
				assert.Equal(t, []interface{}{}, resp["traces"])
			}
		})
	}
}

// ---- Task 4: OSS 文件列表接口测试 ----

func TestListTraceFiles_Authorization(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	seedTraceAuthzTokens(t, db)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")

	tests := []struct {
		name         string
		userID       int
		role         int
		tokenID      int
		expectFiles  bool
		expectSource string
	}{
		{
			name:         "管理员可列举任意 token",
			userID:       1,
			role:         common.RoleAdminUser,
			tokenID:      901,
			expectFiles:  false, // OSS 未配置,返回空列表
			expectSource: "none",
		},
		{
			name:         "非管理员只能列举自己的 token",
			userID:       traceAttackerUserID,
			role:         common.RoleCommonUser,
			tokenID:      traceAttackerTokenID,
			expectFiles:  false,
			expectSource: "none",
		},
		{
			name:         "非管理员查询别人 token 返回空",
			userID:       traceAttackerUserID,
			role:         common.RoleCommonUser,
			tokenID:      traceOwnerTokenID,
			expectFiles:  false,
			expectSource: "none",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTraceFilesAuthzRouter(t, tt.userID, tt.role)

			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", fmt.Sprintf("/api/traces/files?token_id=%d&page=1&page_size=20", tt.tokenID), nil)
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)

			var resp struct {
				Success bool   `json:"success"`
				Source  string `json:"source"`
				Data    struct {
					Files      []map[string]interface{} `json:"files"`
					Total      int                      `json:"total"`
					Page       int                      `json:"page"`
					PageSize   int                      `json:"page_size"`
					NextMarker string                   `json:"next_marker"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))

			assert.Equal(t, tt.expectSource, resp.Source)
			if tt.expectFiles {
				assert.NotEmpty(t, resp.Data.Files)
			} else {
				assert.Empty(t, resp.Data.Files)
			}
		})
	}
}

// 会话轨迹文件列表的时间区间筛选曾完全失效：ListTraceFiles 不解析
// start_time/end_time，listFilesFromOSS 也不接受区间，导致前端传了区间
// 仍返回全量文件。这里锁住区间判定的闭区间语义与单端缺省行为。
func TestTraceFileWithinTimeRange(t *testing.T) {
	const start int64 = 1000
	const end int64 = 2000

	tests := []struct {
		name       string
		modifiedAt int64
		filter     traceFilter
		want       bool
	}{
		{
			name:       "区间内命中",
			modifiedAt: 1500,
			filter:     traceFilter{StartTime: start, EndTime: end},
			want:       true,
		},
		{
			name:       "等于起点命中（闭区间）",
			modifiedAt: start,
			filter:     traceFilter{StartTime: start, EndTime: end},
			want:       true,
		},
		{
			name:       "等于终点命中（闭区间）",
			modifiedAt: end,
			filter:     traceFilter{StartTime: start, EndTime: end},
			want:       true,
		},
		{
			name:       "早于起点排除",
			modifiedAt: start - 1,
			filter:     traceFilter{StartTime: start, EndTime: end},
			want:       false,
		},
		{
			name:       "晚于终点排除",
			modifiedAt: end + 1,
			filter:     traceFilter{StartTime: start, EndTime: end},
			want:       false,
		},
		{
			name:       "仅给起点时不限上界",
			modifiedAt: end + 100000,
			filter:     traceFilter{StartTime: start},
			want:       true,
		},
		{
			name:       "仅给终点时不限下界",
			modifiedAt: 1,
			filter:     traceFilter{EndTime: end},
			want:       true,
		},
		{
			name:       "未给区间时全部放行",
			modifiedAt: 1,
			filter:     traceFilter{},
			want:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, traceFileWithinTimeRange(tt.modifiedAt, tt.filter))
		})
	}
}

// 直接盯住本次 bug 现场：HTTP 层必须把 start_time/end_time 解析进 traceFilter。
// 参数被丢弃时，下游无论如何实现都不可能生效。
func TestParseTraceFileFilter_ParsesTimeRange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var captured traceFilter
	router.GET("/test", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", common.RoleAdminUser)
		captured = parseTraceFileFilter(c)
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		"GET",
		"/test?start_time=1758528000&end_time=1759219200",
		nil,
	)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int64(1758528000), captured.StartTime, "start_time 必须被解析进 filter")
	assert.Equal(t, int64(1759219200), captured.EndTime, "end_time 必须被解析进 filter")
}

func newTraceFilesAuthzRouter(t *testing.T, userID, role int) *gin.Engine {
	t.Helper()
	seedTraceEnabledUser(t, userID, role)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set("role", role)
	})
	router.GET("/api/traces/files", ListTraceFiles)
	return router
}

func TestDownloadTraceFile_Authorization(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	resetTraceOSSClientCache(t)

	// 插入测试 token 数据
	require.NoError(t, db.Create(&model.Token{
		Id:     100,
		UserId: 100,
		Key:    "sk-test100",
		Name:   "test-token-100",
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:     901,
		UserId: 1,
		Key:    "sk-test901",
		Name:   "test-token-901",
	}).Error)

	// Mock OSS 客户端（简单返回预签名 URL）
	mockClient, _ := oss.New("https://mock-endpoint.com", "mock-key", "mock-secret")
	mockBucket, _ := mockClient.Bucket("mock-bucket")
	ossClientCache = mockClient
	ossBucketCache = mockBucket

	// 被拒的用例断言确切状态码；放行的用例只断言「没被闸门拦下」——
	// mock bucket 里并没有真实对象，取流必然失败，具体错误码不是本测试的契约。
	tests := []struct {
		name       string
		userID     int
		role       int
		filePath   string
		rejectCode int // 0 表示应通过授权闸门
	}{
		{
			name:     "管理员可下载任意文件",
			userID:   1,
			role:     common.RoleAdminUser,
			filePath: "traces/test-token-901_901/202608/15/session_abc123.jsonl",
		},
		{
			name:     "非管理员可下载自己的文件",
			userID:   100,
			role:     common.RoleCommonUser,
			filePath: "traces/test-token-100_100/202608/15/session_xyz789.jsonl",
		},
		{
			// 月粒度历史对象与最早的无分层旧对象都必须仍可下载。
			name:     "非管理员可下载自己的月粒度历史文件",
			userID:   100,
			role:     common.RoleCommonUser,
			filePath: "traces/test-token-100_100/202608/session_xyz789.jsonl",
		},
		{
			name:     "非管理员可下载自己的无分层旧文件",
			userID:   100,
			role:     common.RoleCommonUser,
			filePath: "traces/100/session_xyz789.jsonl",
		},
		{
			name:       "非管理员下载别人文件返回 403",
			userID:     100,
			role:       common.RoleCommonUser,
			filePath:   "traces/test-token-901_901/202608/15/session_abc123.jsonl",
			rejectCode: http.StatusForbidden,
		},
		{
			// 日目录不能成为绕过授权的新入口：token 段仍是唯一归属依据。
			name:       "非管理员用日粒度路径下载别人文件仍返回 403",
			userID:     100,
			role:       common.RoleCommonUser,
			filePath:   "traces/test-token-901_901/202609/03/session_other.jsonl",
			rejectCode: http.StatusForbidden,
		},
		{
			name:       "路径校验：拒绝非 traces/ 前缀",
			userID:     1,
			role:       common.RoleAdminUser,
			filePath:   "hacked/path.jsonl",
			rejectCode: http.StatusBadRequest,
		},
		{
			name:       "路径校验：拒绝非 .jsonl 后缀",
			userID:     1,
			role:       common.RoleAdminUser,
			filePath:   "traces/test-token-901_901/202608/15/session_abc123.txt",
			rejectCode: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTraceAuthzRouter(t, tt.userID, tt.role)

			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", fmt.Sprintf("/api/traces/download?file=%s", tt.filePath), nil)
			router.ServeHTTP(w, req)

			if tt.rejectCode != 0 {
				assert.Equal(t, tt.rejectCode, w.Code)
				return
			}
			assert.NotEqual(t, http.StatusForbidden, w.Code, "有权访问的文件不得被判越权")
			assert.NotEqual(t, http.StatusBadRequest, w.Code, "合法对象键不得被判路径非法")
		})
	}
}

// TestParseTraceObjectKeyMatchesUploaderKey 锁住写入侧与查询侧的键格式契约。
//
// 回归背景：parseTraceObjectKey 曾要求 token 段带 token_ 前缀，而
// common.TraceSessionObjectKey 写出的是裸 token_id。结果 OSS 上每个真实对象
// 都在列举时被判非法并 continue，/api/traces/files 恒返回空列表，
// 而当时的授权测试因为关掉了 OSS 从未走进该分支，故未能发现。
func TestParseTraceObjectKeyMatchesUploaderKey(t *testing.T) {
	testTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		tokenID   int
		tokenName string
		sessionID string
		wantSess  string
	}{
		{name: "普通 uuid session", tokenID: 471, tokenName: "test-token", sessionID: "e18b8a75-65bd-48d9-a38e-ed616278aa15", wantSess: "e18b8a75-65bd-48d9-a38e-ed616278aa15"},
		{name: "session 缺失落到 unknown", tokenID: 471, tokenName: "test-token", sessionID: "", wantSess: "unknown"},
		{name: "多位 token_id", tokenID: 1234567, tokenName: "prod-key", sessionID: "abc", wantSess: "abc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := common.TraceSessionObjectKey(tc.tokenID, tc.tokenName, testTime, tc.sessionID)

			parsed, err := parseTraceObjectKey(key)
			require.NoError(t, err, "写入侧键必须能被查询侧解析: %s", key)
			assert.Equal(t, tc.tokenID, parsed.TokenID)
			assert.Equal(t, tc.wantSess, parsed.SessionID)
			assert.Equal(t, "2026-08-15", parsed.DatePartition,
				"日粒度键必须解析出归属日，前端据此按天分组")
		})
	}
}

// TestParseTraceObjectKeyDatePartitionAcrossLayouts 锁住三种共存布局解析出的
// 日期分区：日粒度给到天，月粒度历史对象只能给到月，最早的无分层对象为空。
//
// 这个字段是前端「按天归类」的唯一依据，落到空串就会让文件退回按对象
// 最后修改时间分组 —— 跨天归档的会话会被归到错误的日子。
func TestParseTraceObjectKeyDatePartitionAcrossLayouts(t *testing.T) {
	createdAt := time.Date(2026, 9, 3, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		key  string
		want string
	}{
		{"日粒度", common.TraceSessionObjectKey(471, "prod-key", createdAt, "sess-a"), "2026-09-03"},
		{"月粒度历史", common.TraceSessionObjectKeyMonthly(471, "prod-key", createdAt, "sess-a"), "2026-09"},
		{"最早无分层", common.TraceSessionObjectKeyLegacy(471, "sess-a"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseTraceObjectKey(tc.key)
			require.NoError(t, err)
			assert.Equal(t, 471, parsed.TokenID)
			assert.Equal(t, "sess-a", parsed.SessionID)
			assert.Equal(t, tc.want, parsed.DatePartition)
		})
	}
}

// TestParseTraceObjectKeyRejectsMalformed 确认解析对畸形键 fail-closed，
// 避免下载接口把无法归属的键放过去绕开授权。
func TestParseTraceObjectKeyRejectsMalformed(t *testing.T) {
	bad := []string{
		"traces/session_abc.jsonl",                          // 缺 token 段
		"traces/notanumber/session_a.jsonl",                 // token 段非数字（旧格式）
		"traces/471/session_abc.txt",                        // 后缀不对
		"traces/badname_/202608/15/session_abc.jsonl",       // token_id 为空
		"traces/badname_notnum/202608/15/session_abc.jsonl", // token_id 非数字
		"traces/badname_471/202608/15/session_abc.txt",      // 日粒度但后缀不对
	}
	for _, key := range bad {
		t.Run(key, func(t *testing.T) {
			_, err := parseTraceObjectKey(key)
			assert.Error(t, err, "畸形键必须报错: %s", key)
		})
	}
}

// TestParseTraceObjectKeyTolerantOfBadDateSegment 锁住日期段的宽容边界：
// token 归属明确时，日期段畸形只让 DatePartition 留空，不能整键判非法 ——
// 那会让人工上传或历史遗留的对象凭空不可列举、不可下载。
func TestParseTraceObjectKeyTolerantOfBadDateSegment(t *testing.T) {
	for _, key := range []string{
		"traces/prod-key_471/notadate/session_abc.jsonl",
		"traces/prod-key_471/202608/xx/session_abc.jsonl",
		"traces/prod-key_471/2026/08/15/session_abc.jsonl",
	} {
		t.Run(key, func(t *testing.T) {
			parsed, err := parseTraceObjectKey(key)
			require.NoError(t, err, "日期段畸形不该让对象不可达: %s", key)
			assert.Equal(t, 471, parsed.TokenID)
			assert.Equal(t, "abc", parsed.SessionID)
		})
	}
}

// ---- Task 1: 后端授权闸门测试 ----

func setupTraceGateTestDB(t *testing.T) {
	t.Helper()
	db := setupTraceQueryTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.User{}))
}

func seedTraceGateUser(t *testing.T, recordTrace bool) int {
	t.Helper()
	setting := fmt.Sprintf(`{"record_trace":%v}`, recordTrace)
	user := &model.User{
		Username: fmt.Sprintf("testuser_%d", common.GetRandomInt(9999)),
		Password: "unused",
		Role:     common.RoleCommonUser,
		Setting:  setting,
	}
	require.NoError(t, model.DB.Create(user).Error)
	return user.Id
}

func newTraceGateContext(userID, role int) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("id", userID)
	c.Set("role", role)
	return c, w
}

func TestTraceQueryAllowed_BothSwitchesOn_Allows(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTraceGateTestDB(t)
	traceWas := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(traceWas) })

	userID := seedTraceGateUser(t, true)
	c, w := newTraceGateContext(userID, common.RoleCommonUser)

	assert.True(t, traceQueryAllowed(c))
	assert.Equal(t, http.StatusOK, w.Code, "放行时不得写入任何错误响应")
}

func TestTraceQueryAllowed_UserSwitchOff_Denies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTraceGateTestDB(t)
	traceWas := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(traceWas) })

	userID := seedTraceGateUser(t, false)
	c, w := newTraceGateContext(userID, common.RoleCommonUser)

	assert.False(t, traceQueryAllowed(c))
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestTraceQueryAllowed_AdminWithSwitchOff_Denies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTraceGateTestDB(t)
	traceWas := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(traceWas) })

	userID := seedTraceGateUser(t, false)
	c, w := newTraceGateContext(userID, common.RoleAdminUser)

	assert.False(t, traceQueryAllowed(c))
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestTraceQueryAllowed_GlobalOff_DeniesEvenWithUserSwitchOn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTraceGateTestDB(t)
	traceWas := common.TraceEnabled()
	common.SetTraceEnabled(false)
	t.Cleanup(func() { common.SetTraceEnabled(traceWas) })

	userID := seedTraceGateUser(t, true)
	c, w := newTraceGateContext(userID, common.RoleCommonUser)

	assert.False(t, traceQueryAllowed(c))
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// TestResolveTraceQueryScope_SameNameTokensGetNewFormatPrefixes 锁住线上故障：
// 两个同名 token（TAN/466、TAN/482）按名称筛选时，ListTraceFiles 只装配了
// AllowedTokenIDs 而漏掉 TokenIndex，tokenScopedPrefixes 取不到名称，
// 只生成旧前缀 traces/466/、traces/482/，而数据实际写在
// traces/TAN_466/{YYYYMM}/ 下，导致筛选结果为空——且同名的两个 token
// 一个都查不到。
func TestResolveTraceQueryScope_SameNameTokensGetNewFormatPrefixes(t *testing.T) {
	db := setupTraceQueryTestDB(t)
	const (
		userID  = 114
		tokenA  = 466
		tokenB  = 482
		sameNam = "TAN"
	)
	require.NoError(t, db.Create(&[]model.Token{
		{Id: tokenA, UserId: userID, Name: sameNam, Key: "tankey466000000000000000000000aa"},
		{Id: tokenB, UserId: userID, Name: sameNam, Key: "tankey482000000000000000000000bb"},
	}).Error)

	f := callerScope(userID, false)
	f.TokenName = sameNam

	scoped, prefixes, err := resolveTraceQueryScope(f)
	require.NoError(t, err)

	// 两个同名 token 都必须进入授权集合，否则其中一个的轨迹永久不可见。
	assert.Contains(t, scoped.AllowedTokenIDs, tokenA)
	assert.Contains(t, scoped.AllowedTokenIDs, tokenB)

	// 关键断言：新格式前缀必须存在。缺 TokenIndex 时这两条会消失。
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(tokenA, sameNam))
	assert.Contains(t, prefixes, common.TraceTokenObjectPrefix(tokenB, sameNam))

	// 写入侧产出的真实对象键必须被前缀命中，覆盖月份目录层。
	created := time.Date(2026, 9, 2, 18, 48, 30, 0, time.UTC)
	for _, tokenID := range []int{tokenA, tokenB} {
		key := common.TraceSessionObjectKey(tokenID, sameNam, created, "sess-abc")
		matched := false
		for _, p := range prefixes {
			if strings.HasPrefix(key, p) {
				matched = true
				break
			}
		}
		assert.True(t, matched, "uploader key %q 未被任何前缀命中: %v", key, prefixes)
	}
}
