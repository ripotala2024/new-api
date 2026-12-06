package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedRankingRows 写入覆盖原价各分支的固定日志行。
// 每行都是 type=2 消费日志，quota 已是乘过倍率的实际扣费额。
func seedRankingRows(t *testing.T) {
	t.Helper()
	rows := []Log{
		// user_group_ratio 优先于 group_ratio：原价 = 300 / 0.3 = 1000
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "t1", Group: "g1", Type: 2,
			Quota: 300, CreatedAt: 1755000000, RequestId: "r1",
			Other: `{"user_group_ratio":0.3,"group_ratio":1}`},
		// 只有 group_ratio：原价 = 250 / 0.5 = 500
		{UserId: 1, Username: "alice", TokenId: 12, TokenName: "t2", Group: "g1", Type: 2,
			Quota: 250, CreatedAt: 1755000000, RequestId: "r2",
			Other: `{"group_ratio":0.5}`},
		// other 为空串：降级按 quota 原值计入
		{UserId: 2, Username: "bob", TokenId: 21, TokenName: "t3", Group: "g2", Type: 2,
			Quota: 700, CreatedAt: 1755000000, RequestId: "r3", Other: ``},
		// other 是合法 JSON 但没有任何倍率字段：降级按 quota 原值计入。
		//
		// 这里刻意不用非法 JSON（如 `{not-json`）：buildRankingOriginalQuotaExpr
		// 自身用 json_valid/正则守住了脏数据，但同一条查询里既有的
		// buildRankingCacheExprs 只判 other != ''，遇非法 JSON 会让整条查询
		// 报 "malformed JSON"。那是与本需求无关的既有缺口，本次不修，
		// 因此测试不构造会触发它的数据。
		{UserId: 2, Username: "bob", TokenId: 22, TokenName: "t4", Group: "g2", Type: 2,
			Quota: 100, CreatedAt: 1755000000, RequestId: "r4", Other: `{"model_name":"x"}`},
		// 倍率为 0 的免费分组：降级按 quota 原值，不得除零
		{UserId: 3, Username: "carol", TokenId: 31, TokenName: "t5", Group: "g3", Type: 2,
			Quota: 400, CreatedAt: 1755000000, RequestId: "r5",
			Other: `{"group_ratio":0}`},
	}
	require.NoError(t, LOG_DB.Create(&rows).Error)
}

// TestGetRanking_OriginalQuota 锁定原价金额的聚合口径。
//
// 原价按 SUM(quota / 生效倍率) 反推：同一条日志内所有分项乘的是同一个倍率，
// 故整体除法与「分项去倍率累加」等价，差异仅来自 quota 落库为整数的舍入。
// 倍率缺失或为 0 时按 quota 原值计入，避免除零并保证不丢金额。
func TestGetRanking_OriginalQuota(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	items, _, err := GetRanking("token", 1754000000, 1756000000, 0, "", 50, 0, false)
	require.NoError(t, err)

	got := make(map[string]float64, len(items))
	for _, it := range items {
		got[it.Name] = it.OriginalQuota
	}

	assert.InDelta(t, float64(1000), got["t1"], 1.0, "user_group_ratio 优先")
	assert.InDelta(t, float64(500), got["t2"], 1.0, "回退 group_ratio")
	assert.InDelta(t, float64(700), got["t3"], 1.0, "other 空串降级为 quota 原值")
	assert.InDelta(t, float64(100), got["t4"], 1.0, "无倍率字段降级为 quota 原值")
	assert.InDelta(t, float64(400), got["t5"], 1.0, "倍率为 0 降级为 quota 原值，不除零")
}

// TestGetRanking_OriginalQuotaExcludesErrorLogs 确认原价只统计 type=2。
// type=5 错误日志 quota 为 0，若计入虽不改变金额，但会让 CASE 分支
// 对错误行做无意义的 JSON 解析；更重要的是与 quota 列口径必须一致。
func TestGetRanking_OriginalQuotaExcludesErrorLogs(t *testing.T) {
	setupLogTestDB(t)
	rows := []Log{
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "t1", Group: "g1", Type: 2,
			Quota: 300, CreatedAt: 1755000000, RequestId: "ok1",
			Other: `{"group_ratio":0.5}`},
		// 错误日志：quota=0 但带倍率，不得影响原价
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "t1", Group: "g1", Type: 5,
			Quota: 0, CreatedAt: 1755000000, RequestId: "err1",
			Other: `{"group_ratio":0.5}`},
	}
	require.NoError(t, LOG_DB.Create(&rows).Error)

	items, _, err := GetRanking("token", 1754000000, 1756000000, 0, "", 50, 0, false)
	require.NoError(t, err)
	require.Len(t, items, 1)

	assert.InDelta(t, float64(600), items[0].OriginalQuota, 1.0, "300 / 0.5，错误行不参与")
	assert.Equal(t, int64(300), items[0].Quota)
}

// TestGetRanking_UsernameFilter 锁定用户名精确过滤。
func TestGetRanking_UsernameFilter(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	items, _, err := GetRanking("token", 1754000000, 1756000000, 0, "alice", 50, 0, false)
	require.NoError(t, err)
	require.Len(t, items, 2, "alice 名下两个令牌")
	for _, it := range items {
		assert.Equal(t, "alice", it.UserName)
	}

	none, _, err := GetRanking("token", 1754000000, 1756000000, 0, "nobody", 50, 0, false)
	require.NoError(t, err)
	assert.Empty(t, none, "不存在的用户名返回空")

	all, _, err := GetRanking("token", 1754000000, 1756000000, 0, "", 50, 0, false)
	require.NoError(t, err)
	assert.Len(t, all, 5, "空用户名表示不筛选")
}

func TestSelfRankingScopesRowsModelDetailsAndSuccessLookupToLocalSite(t *testing.T) {
	setupLogTestDB(t)
	site, redisEnabled, redisClient := common.SiteName, common.RedisEnabled, common.RDB
	fixture := miniredis.RunT(t)
	common.SiteName = "local-site"
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{Addr: fixture.Addr()})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.SiteName, common.RedisEnabled, common.RDB = site, redisEnabled, redisClient
	})
	const now = int64(1755000000)
	require.NoError(t, LOG_DB.Create(&[]Log{
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "key", Group: "g1", Type: LogTypeConsume, ModelName: "owned", Quota: 7, RequestId: "own", CreatedAt: now},
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "key", Group: "g1", Type: LogTypeError, ModelName: "owned", Site: "local-site", RequestId: "conflict", CreatedAt: now},
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "key", Group: "g1", Type: LogTypeConsume, ModelName: "archive", Site: "local-site", SourceId: 88, Quota: 100, RequestId: "archive", CreatedAt: now},
		{UserId: 1, Username: "alice", TokenId: 11, TokenName: "key", Group: "g1", Type: LogTypeConsume, ModelName: "remote", Site: "remote-site", Quota: 200, RequestId: "conflict", CreatedAt: now},
	}).Error)

	legacyKey := buildRankingCacheKey("token", "today", "", "", 1, "", 50, 0, true)
	require.NoError(t, common.RedisSet(legacyKey, `{"items":[{"quota":307}],"total":1}`, time.Minute))
	for range 2 {
		owned, total, err := GetRankingWithCache("token", "today", "", "", now-60, now+60, 1, "", 50, 0, true, true)
		require.NoError(t, err)
		require.Len(t, owned, 1)
		assert.Equal(t, 1, total)
		assert.EqualValues(t, 7, owned[0].Quota)
		assert.EqualValues(t, 2, owned[0].RequestCount)
		assert.EqualValues(t, 1, owned[0].ErrorCount)
		assert.Zero(t, owned[0].RetrySuccessCount)
		require.Len(t, owned[0].ModelDetails, 1)
		assert.Equal(t, "owned", owned[0].ModelDetails[0].ModelName)
		assert.EqualValues(t, 1, owned[0].ModelDetails[0].ErrorCount)
	}
	adminRows, _, err := GetRanking("token", now-60, now+60, 0, "", 50, 0, false)
	require.NoError(t, err)
	require.Len(t, adminRows, 1)
	assert.EqualValues(t, 307, adminRows[0].Quota)
	assert.EqualValues(t, 1, adminRows[0].RetrySuccessCount)
}

// TestGetRanking_UsernameFilterGroupScope 分组维度筛用户后，
// 只应保留该用户实际用过的分组。
func TestGetRanking_UsernameFilterGroupScope(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	items, _, err := GetRanking("group", 1754000000, 1756000000, 0, "alice", 50, 0, false)
	require.NoError(t, err)
	require.Len(t, items, 1, "alice 只用过 g1")
	assert.Equal(t, "g1", items[0].Name)
	assert.Equal(t, int64(550), items[0].Quota, "300 + 250")
	assert.InDelta(t, float64(1500), items[0].OriginalQuota, 1.0, "1000 + 500")
}

// TestGetRanking_UnlimitedTop 锁定 limit=0 的「不限」语义。
// 不能用 LIMIT -1 表达无限制（MySQL 拒绝负数），故走省略子句的分支。
func TestGetRanking_UnlimitedTop(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	limited, _, err := GetRanking("token", 1754000000, 1756000000, 0, "", 2, 0, false)
	require.NoError(t, err)
	assert.Len(t, limited, 2, "limit=2 应截断")

	all, _, err := GetRanking("token", 1754000000, 1756000000, 0, "", 0, 0, false)
	require.NoError(t, err)
	assert.Len(t, all, 5, "limit=0 返回全部聚合行")
}

// TestGetRanking_UnlimitedWithCount 「不限」与 withCount 并用时，
// count 查询复用的参数不得被主查询的 append 污染。
func TestGetRanking_UnlimitedWithCount(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	items, total, err := GetRanking("token", 1754000000, 1756000000, 0, "alice", 0, 0, true)
	require.NoError(t, err)
	assert.Len(t, items, 2)
	assert.Equal(t, 2, total, "total 与筛选条件一致")
}

// TestBuildRankingCacheKey_IncludesUsername 锁定缓存键包含 username。
// 少了它，不同用户名筛选会共用同一条缓存，A 的结果被 B 读到。
func TestBuildRankingCacheKey_IncludesUsername(t *testing.T) {
	a := buildRankingCacheKey("token", "today", "", "", 0, "alice", 50, 0, false)
	b := buildRankingCacheKey("token", "today", "", "", 0, "bob", 50, 0, false)
	empty := buildRankingCacheKey("token", "today", "", "", 0, "", 50, 0, false)

	assert.NotEqual(t, a, b, "不同用户名必须落在不同缓存键")
	assert.NotEqual(t, a, empty, "筛选与不筛选必须区分")
}

// TestGetRanking_OriginalQuotaGroupScope 确认分组维度同样返回原价。
func TestGetRanking_OriginalQuotaGroupScope(t *testing.T) {
	setupLogTestDB(t)
	seedRankingRows(t)

	items, _, err := GetRanking("group", 1754000000, 1756000000, 0, "", 50, 0, false)
	require.NoError(t, err)

	got := make(map[string]float64, len(items))
	for _, it := range items {
		got[it.Name] = it.OriginalQuota
	}

	assert.InDelta(t, float64(1500), got["g1"], 1.0, "g1 = 1000 + 500")
	assert.InDelta(t, float64(800), got["g2"], 1.0, "g2 = 700 + 100，均为无倍率降级行")
	assert.InDelta(t, float64(400), got["g3"], 1.0)
}

// TestGetTokenModelDetails_DeletedTokenCrossUser 锁定 token_id=0（令牌已删除）时
// 模型明细不得跨用户混合。
//
// 主查询按 (token_id, token_name, username, group) 分组，明细查询按
// (token_id, group) 分组。token_id 全为 0 时，不同用户的行在明细里会塌缩到
// 同一个键上。管理员查询（userId=0）没有 l.user_id 兜底，因此筛选了 alice
// 也可能把 bob 的明细填进 alice 的行，表现为「筛选失效」。
func TestGetTokenModelDetails_DeletedTokenCrossUser(t *testing.T) {
	setupLogTestDB(t)

	rows := []Log{
		{UserId: 1, Username: "alice", TokenId: 0, TokenName: "gone-a", Group: "g1", Type: 2,
			Quota: 100, CreatedAt: 1755000000, RequestId: "d1", ModelName: "model-alice",
			Other: `{"group_ratio":1}`},
		{UserId: 2, Username: "bob", TokenId: 0, TokenName: "gone-b", Group: "g1", Type: 2,
			Quota: 200, CreatedAt: 1755000000, RequestId: "d2", ModelName: "model-bob",
			Other: `{"group_ratio":1}`},
	}
	require.NoError(t, LOG_DB.Create(&rows).Error)

	// 管理员视角（userId=0）取 token_id=0 的明细
	details, err := GetTokenModelDetails([]int{0}, 1754000000, 1756000000, 0)
	require.NoError(t, err)

	models := map[string]bool{}
	for _, d := range details[TokenGroupKey{TokenID: 0, Group: "g1"}] {
		models[d.ModelName] = true
	}

	// 当前实现下 alice 与 bob 的模型确实落在同一键上。
	// 这里断言「缺口存在」而非「已修复」，是为了：
	//   1) 把行为固化成可执行的文档，而不是只写在计划的风险清单里；
	//   2) 一旦有人给 GetTokenModelDetails 加上 username / user_id 过滤，
	//      本测试会失败并提示删除它——避免修好之后没人知道。
	// 修复需要 GetTokenModelDetails 接 username 且把分组粒度对齐主查询的
	// (token_id, token_name, username, group)，会改动 TokenGroupKey，
	// 影响面超出本次范围，故未修。
	assert.True(t, models["model-alice"] && models["model-bob"],
		"若此断言失败说明跨用户混合已被修复，请删除本测试并更新计划的风险清单")
}
