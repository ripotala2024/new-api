package controller

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件是写入侧与查询侧的集成测试。
//
// 为什么不做真正的端到端（起 OSS、跑 uploader、调 HTTP）：
// 查询侧直连 *oss.Bucket 这个具体类型（trace_query.go:24），不是接口，
// 无法注入内存实现；而 Uploader 在 main 包，其未导出符号也无法跨包调用。
// 真端到端需要先给查询侧引入存储接口，那是独立的重构。
//
// 因此这里覆盖的是「链路契约」：用 common 包这个两侧唯一真相源生成
// 写入侧必然产出的对象键，再让查询侧的真实函数（前缀构造 → 键解析 →
// 授权过滤 → 记录匹配）逐环节处理，确认整条链路不断裂。
// 这能捕获两侧格式漂移，也就是本次路径变更最主要的风险。

// simulateListObjects 模拟 OSS ListObjects 的前缀匹配语义：
// 返回 keys 中所有以 prefix 开头的键。OSS 的前缀匹配是纯字符串前缀，
// 不理解目录层级，这也是为什么旧前缀必须带尾斜杠。
func simulateListObjects(keys []string, prefix string) []string {
	matched := make([]string, 0)
	for _, k := range keys {
		if strings.HasPrefix(k, prefix) {
			matched = append(matched, k)
		}
	}
	return matched
}

// collectViaPrefixes 走完整查询链路：构造前缀 → 列举 → 解析 → 去重，
// 返回最终可见的 (tokenID, sessionID) 集合。
// 去重逻辑与 listFilesFromOSS 保持一致（新旧路径共存期同一会话会被
// 两个前缀各命中一次）。
// 返回 对象键 -> "tokenID/sessionID"。以对象键为键是因为同一会话跨月时
// 会有多个对象，它们都是有效数据，不能被折叠成一条。
func collectViaPrefixes(t *testing.T, allKeys []string, f traceFilter) map[string]string {
	t.Helper()

	prefixes := buildTraceListPrefixes(f)
	visible := make(map[string]string) // 对象键 -> "tokenID/sessionID"
	seen := make(map[string]struct{})  // 已见到新路径对象的会话

	for _, prefix := range prefixes {
		for _, key := range simulateListObjects(allKeys, prefix) {
			if !strings.HasSuffix(key, ".jsonl") {
				continue
			}
			parsed, err := parseTraceObjectKey(key)
			if err != nil {
				continue
			}
			if f.RestrictToCaller {
				if _, allowed := f.AllowedTokenIDs[parsed.TokenID]; !allowed {
					continue
				}
			}
			// 与 listFilesFromOSS 一致：带日期分层的对象一律保留（跨天/跨月
			// 拆分的多个对象都是有效数据），只有最早的无分层旧对象在同会话
			// 已有新对象时才跳过。
			dedupeKey := fmt.Sprintf("%d/%s", parsed.TokenID, parsed.SessionID)
			if isLegacyTraceObjectKey(key) {
				if _, migrated := seen[dedupeKey]; migrated {
					continue
				}
			}
			seen[dedupeKey] = struct{}{}
			visible[key] = dedupeKey
		}
	}
	return visible
}

// sessionsOf 把 collectViaPrefixes 的结果折叠成会话集合，供只关心
// 「哪些会话可见」的断言使用。关心对象个数的断言直接看 visible。
func sessionsOf(visible map[string]string) map[string]int {
	out := make(map[string]int)
	for _, sess := range visible {
		out[sess]++
	}
	return out
}

// TestIntegration_NewFormatWriteThenQuery 覆盖最主要的正向链路：
// 写入侧按新格式产出对象，查询侧只给 token_id 就能全部找回。
func TestIntegration_NewFormatWriteThenQuery(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"

	// 写入侧在不同月份、同月不同天各产出会话，模拟长期运行。
	writtenKeys := []string{
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC), "sess-june"),
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 7, 15, 9, 0, 0, 0, time.UTC), "sess-july"),
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC), "sess-august-1st"),
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 8, 31, 23, 59, 0, 0, time.UTC), "sess-august-31st"),
	}

	visible := collectViaPrefixes(t, writtenKeys, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	// token 级前缀依赖 ListObjects 递归，必须跨越全部月份与日目录。
	require.Len(t, visible, 4, "各月各日的会话都应可见，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-june", tokenID))
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-july", tokenID))
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-august-1st", tokenID))
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-august-31st", tokenID))
}

// TestIntegration_MonthlyLayoutStillQueryable 覆盖过渡期：分日之前写下的
// 月粒度对象（traces/{name}_{id}/{YYYYMM}/session_*.jsonl）必须继续可查。
// 桶里这类对象量很大，前缀构造漏掉它们等于历史轨迹整体不可见。
//
// TODO(migration): 历史对象重整到日目录后删除。
func TestIntegration_MonthlyLayoutStillQueryable(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	createdAt := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	allKeys := []string{
		common.TraceSessionObjectKeyMonthly(tokenID, tokenName, createdAt, "sess-monthly"),
		common.TraceSessionObjectKey(tokenID, tokenName, createdAt, "sess-daily"),
	}

	visible := collectViaPrefixes(t, allKeys, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 2, "月粒度与日粒度对象都应可见，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-monthly", tokenID))
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-daily", tokenID))
}

// TestIntegration_DayScopedPrefixesCoverAllLayouts 覆盖按日收敛的前缀集合：
// 给定时间区间时前缀收窄到日目录，但同月的月粒度历史对象与最早的
// 无分层旧对象都不能因此丢失。
//
// 这是本次分日改造最容易出错的地方：只加日前缀会让历史对象整体不可见。
func TestIntegration_DayScopedPrefixesCoverAllLayouts(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"

	// 区间取「今天」，与前端默认筛选一致。
	now := time.Now()
	dayKey := common.TraceSessionObjectKey(tokenID, tokenName, now, "sess-today")
	monthlyKey := common.TraceSessionObjectKeyMonthly(tokenID, tokenName, now, "sess-monthly")
	legacyKey := common.TraceSessionObjectKeyLegacy(tokenID, "sess-ancient")

	f := traceFilter{
		TokenID:    tokenID,
		StartTime:  startOfLocalDay(now).Unix(),
		EndTime:    now.Unix(),
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	}

	prefixes := buildTraceListPrefixes(f)
	assert.NotContains(t, prefixes, common.TraceTokenObjectPrefix(tokenID, tokenName),
		"有时间区间时不该退回 token 级递归列举")

	visible := collectViaPrefixes(t, []string{dayKey, monthlyKey, legacyKey}, f)

	require.Len(t, visible, 3, "三种布局的对象都应可见，实际: %v", visible)
	assert.Contains(t, visible, dayKey)
	assert.Contains(t, visible, monthlyKey)
	assert.Contains(t, visible, legacyKey)
}

// TestIntegration_DayScopedPrefixesExcludeOtherDays 锁住按日收敛真的收窄了范围：
// 区间外的日目录不该被列举，否则「分到天」只是换个路径，下载仍要扫全月。
func TestIntegration_DayScopedPrefixesExcludeOtherDays(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"

	now := time.Now()
	todayKey := common.TraceSessionObjectKey(tokenID, tokenName, now, "sess-today")
	// 30 天前远超 lookback 补偿，必须落在收敛范围之外。
	oldKey := common.TraceSessionObjectKey(tokenID, tokenName, now.AddDate(0, 0, -30), "sess-old")

	visible := collectViaPrefixes(t, []string{todayKey, oldKey}, traceFilter{
		TokenID:    tokenID,
		StartTime:  startOfLocalDay(now).Unix(),
		EndTime:    now.Unix(),
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	assert.Contains(t, visible, todayKey, "当天对象必须可见")
	assert.NotContains(t, visible, oldKey, "区间外的日目录不该被列举")
}

// TestIntegration_OvernightSessionVisibleInTodayRange 锁住跨零点会话的可见性。
//
// 会话要静默 TRACE_SESSION_TIMEOUT 才归档，路径日期取会话最早记录的时间戳。
// 因此一个 23:50 开始、次日 00:30 归档的会话，文件在「昨天」的日目录里，
// 而用户按默认的「今天」区间查询 —— 若日前缀不向前补偿天数，这个文件就查不到。
func TestIntegration_OvernightSessionVisibleInTodayRange(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"

	now := time.Now()
	yesterdayLate := startOfLocalDay(now).Add(-10 * time.Minute) // 昨天 23:50
	overnightKey := common.TraceSessionObjectKey(tokenID, tokenName, yesterdayLate, "sess-overnight")

	visible := collectViaPrefixes(t, []string{overnightKey}, traceFilter{
		TokenID:    tokenID,
		StartTime:  startOfLocalDay(now).Unix(),
		EndTime:    now.Unix(),
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Contains(t, visible, overnightKey,
		"跨零点会话落在昨天的日目录，按今天查询仍必须可见")
}

// TestIntegration_CrossDaySessionKeepsBothObjects 覆盖跨天会话：后续记录落进
// 新的日目录，产生同 sessionID 的两个对象。两者内容不同、都是有效数据，
// 不可被 token+session 去重折叠。
func TestIntegration_CrossDaySessionKeepsBothObjects(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	const sessionID = "sess-overnight"

	beforeKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 8, 15, 23, 50, 0, 0, time.UTC), sessionID)
	afterKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 8, 16, 0, 20, 0, 0, time.UTC), sessionID)
	require.NotEqual(t, beforeKey, afterKey, "跨天应产出不同对象键")

	visible := collectViaPrefixes(t, []string{beforeKey, afterKey}, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 2,
		"跨天拆分的两个对象都应可见，不可被去重折叠，实际: %v", visible)
	assert.Contains(t, visible, beforeKey, "零点前那段记录不可丢失")
	assert.Contains(t, visible, afterKey, "零点后那段记录不可丢失")
}

// TestIntegration_LegacyAndNewCoexist 覆盖过渡期核心场景：
// 部分会话已迁移到新路径、部分仍在旧路径，查询必须两者都能看到。
//
// TODO(migration): 历史数据人工迁移完成后，本测试应随 legacy 分支一起删除。
func TestIntegration_LegacyAndNewCoexist(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	allKeys := []string{
		// 未迁移的历史会话，仍在旧路径
		common.TraceSessionObjectKeyLegacy(tokenID, "sess-old-a"),
		common.TraceSessionObjectKeyLegacy(tokenID, "sess-old-b"),
		// 新写入的会话，在新路径
		common.TraceSessionObjectKey(tokenID, tokenName, writeTime, "sess-new"),
	}

	visible := collectViaPrefixes(t, allKeys, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 3, "新旧路径的会话都应可见，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-old-a", tokenID), "未迁移的历史会话不可丢失")
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-old-b", tokenID))
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-new", tokenID))
}

// TestIntegration_MigratedSessionNotDuplicated 覆盖迁移是复制而非移动
// 带来的重复：同一会话同时存在于新旧路径时，查询结果必须只有一条。
//
// TODO(migration): 迁移完成并清理旧文件后可删除
func TestIntegration_MigratedSessionNotDuplicated(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	const sessionID = "sess-migrated"
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	newKey := common.TraceSessionObjectKey(tokenID, tokenName, writeTime, sessionID)
	allKeys := []string{
		newKey,
		common.TraceSessionObjectKeyLegacy(tokenID, sessionID), // 迁移后旧文件仍在
	}

	visible := collectViaPrefixes(t, allKeys, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 1, "同一会话不应因新旧路径共存而重复，实际: %v", visible)
	assert.Contains(t, visible, newKey,
		"应保留新路径对象，旧路径的重复副本被去掉")
}

// TestIntegration_CrossMonthSessionKeepsBothObjects 锁住跨月会话的行为：
// 会话聊到跨月时后续记录落进新月份目录，产生同 sessionID 的两个对象。
// 两者内容不同、都是有效数据，查询必须都能看到，不可被去重折叠。
//
// 这里区别于 TestIntegration_MigratedSessionNotDuplicated：那里是同一份
// 数据在新旧路径的重复副本（该去重），这里是不同时段的不同数据（不该去重）。
func TestIntegration_CrossMonthSessionKeepsBothObjects(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	const sessionID = "sess-long-running"

	juneKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 6, 30, 23, 50, 0, 0, time.UTC), sessionID)
	julyKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 7, 1, 0, 10, 0, 0, time.UTC), sessionID)
	require.NotEqual(t, juneKey, julyKey, "跨月应产出不同对象键")

	visible := collectViaPrefixes(t, []string{juneKey, julyKey}, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 2,
		"跨月拆分的两个对象都应可见，不可被 token+session 去重折叠，实际: %v", visible)
	assert.Contains(t, visible, juneKey, "六月那段记录不可丢失")
	assert.Contains(t, visible, julyKey, "七月那段记录不可丢失")
}

// TestIntegration_CrossMonthPlusLegacyDedupe 覆盖两种情形叠加：
// 跨月拆出两个新路径对象，同时旧路径还残留一份未清理的副本。
// 新路径两个都保留，旧路径那份去掉。
//
// TODO(migration): 迁移完成并清理旧文件后可删除
func TestIntegration_CrossMonthPlusLegacyDedupe(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	const sessionID = "sess-long-running"

	juneKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 6, 30, 23, 50, 0, 0, time.UTC), sessionID)
	julyKey := common.TraceSessionObjectKey(tokenID, tokenName,
		time.Date(2026, 7, 1, 0, 10, 0, 0, time.UTC), sessionID)
	legacyKey := common.TraceSessionObjectKeyLegacy(tokenID, sessionID)

	visible := collectViaPrefixes(t, []string{juneKey, julyKey, legacyKey}, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 2, "应保留两个新路径对象、去掉旧路径副本，实际: %v", visible)
	assert.Contains(t, visible, juneKey)
	assert.Contains(t, visible, julyKey)
	assert.NotContains(t, visible, legacyKey, "旧路径副本应被去重掉")
}

// TestIntegration_DeletedTokenStillQueryable 覆盖 token 已删除但 OSS
// 仍有历史轨迹的场景：拿不到 token 名称时只能靠旧前缀，数据不能不可达。
func TestIntegration_DeletedTokenStillQueryable(t *testing.T) {
	const tokenID = 999

	allKeys := []string{
		common.TraceSessionObjectKeyLegacy(tokenID, "sess-orphan"),
	}

	// TokenIndex 为空，模拟 token 已从数据库删除
	visible := collectViaPrefixes(t, allKeys, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{},
	})

	require.Len(t, visible, 1, "token 删除后历史轨迹仍应可查，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-orphan", tokenID))
}

// TestIntegration_CrossTokenIsolation 覆盖授权边界在完整链路上成立：
// 受限调用者查询时，别人 token 的对象既不该被前缀命中，也不该通过过滤。
func TestIntegration_CrossTokenIsolation(t *testing.T) {
	const myToken = 471
	const otherToken = 472
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	allKeys := []string{
		common.TraceSessionObjectKey(myToken, "my-key", writeTime, "sess-mine"),
		common.TraceSessionObjectKey(otherToken, "other-key", writeTime, "sess-theirs"),
		common.TraceSessionObjectKeyLegacy(otherToken, "sess-theirs-old"),
	}

	visible := collectViaPrefixes(t, allKeys, traceFilter{
		RestrictToCaller: true,
		CallerUserID:     7,
		AllowedTokenIDs:  map[int]struct{}{myToken: {}},
		TokenIndex:       map[int]tokenMeta{myToken: {Name: "my-key", Key: "sk-mine"}},
	})

	require.Len(t, visible, 1, "只应看到自己的会话，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-mine", myToken))
	for k := range visible {
		assert.NotContains(t, k, fmt.Sprintf("%d/", otherToken), "泄漏了他人 token 的轨迹: %s", k)
	}
}

// TestIntegration_AdjacentTokenIDNotBled 覆盖旧前缀的尾斜杠约束在完整
// 链路上生效：traces/47/ 不得命中 traces/471/ 的对象。
// 这是跨 token 泄漏的真实途径——token id 存在前缀包含关系时尤其危险。
func TestIntegration_AdjacentTokenIDNotBled(t *testing.T) {
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	allKeys := []string{
		common.TraceSessionObjectKeyLegacy(47, "sess-47"),
		common.TraceSessionObjectKeyLegacy(471, "sess-471"),
		common.TraceSessionObjectKey(471, "token-471", writeTime, "sess-471-new"),
	}

	visible := collectViaPrefixes(t, allKeys, traceFilter{
		TokenID:    47,
		TokenIndex: map[int]tokenMeta{47: {Name: "token-47", Key: "sk-47"}},
	})

	require.Len(t, visible, 1, "token 47 不应命中 token 471 的对象，实际: %v", visible)
	assert.Contains(t, sessionsOf(visible), "47/sess-47")
}

// TestIntegration_TokenNameWithSpecialChars 覆盖令牌名称含特殊字符时
// 写入侧的转义与查询侧的前缀构造、键解析仍然一致。
// 名称是用户可控输入，这里是注入与路径混淆的入口。
func TestIntegration_TokenNameWithSpecialChars(t *testing.T) {
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		tokenName string
	}{
		{name: "含斜杠", tokenName: "team/prod"},
		{name: "含空格", tokenName: "my key"},
		{name: "含中文", tokenName: "生产密钥"},
		{name: "含下划线", tokenName: "my_key_v2"},
		{name: "纯数字名称", tokenName: "12345"},
		{name: "空名称", tokenName: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const tokenID = 471
			key := common.TraceSessionObjectKey(tokenID, tc.tokenName, writeTime, "sess-x")

			visible := collectViaPrefixes(t, []string{key}, traceFilter{
				TokenID:    tokenID,
				TokenIndex: map[int]tokenMeta{tokenID: {Name: tc.tokenName, Key: "sk-x"}},
			})

			require.Len(t, visible, 1,
				"名称 %q 下写入的对象 %q 必须可查", tc.tokenName, key)
			assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/sess-x", tokenID))
		})
	}
}

// TestIntegration_SessionScopedQueryAcrossMonths 覆盖按 session_id 查询：
// 查询侧不知道会话落在哪个月，必须靠 token 级前缀递归列举后再过滤。
func TestIntegration_SessionScopedQueryAcrossMonths(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	const targetSession = "sess-target"

	allKeys := []string{
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC), "sess-other"),
		// 目标会话在更晚的月份，前缀不含月份信息，只能靠递归找到
		common.TraceSessionObjectKey(tokenID, tokenName, time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), targetSession),
	}

	f := traceFilter{
		TokenID:    tokenID,
		SessionID:  targetSession,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	}

	// 链路上 session 过滤发生在键解析之后，这里复现该顺序。
	visible := collectViaPrefixes(t, allKeys, f)
	filtered := make(map[string]string)
	for objKey, sess := range visible {
		parsed, err := parseTraceObjectKey(objKey)
		require.NoError(t, err)
		if strings.Contains(parsed.SessionID, f.SessionID) {
			filtered[objKey] = sess
		}
	}

	require.Len(t, filtered, 1, "跨月份的目标会话应被找到，实际: %v", filtered)
	assert.Contains(t, sessionsOf(filtered), fmt.Sprintf("%d/%s", tokenID, targetSession))
}

// TestIntegration_EmptySessionIDRoundTrip 覆盖 session_id 缺失时写入侧
// 落到 unknown、查询侧仍能解析回 unknown 的闭环。
func TestIntegration_EmptySessionIDRoundTrip(t *testing.T) {
	const tokenID = 471
	const tokenName = "prod-key"
	writeTime := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	key := common.TraceSessionObjectKey(tokenID, tokenName, writeTime, "")

	visible := collectViaPrefixes(t, []string{key}, traceFilter{
		TokenID:    tokenID,
		TokenIndex: map[int]tokenMeta{tokenID: {Name: tokenName, Key: "sk-x"}},
	})

	require.Len(t, visible, 1)
	assert.Contains(t, sessionsOf(visible), fmt.Sprintf("%d/unknown", tokenID),
		"空 session 应闭环为 unknown")
}
