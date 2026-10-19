package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// newRun 构造一条待写入的运行记录。
func newRun(tier, model, depth string) *Run {
	return &Run{
		TierID:    tier,
		Model:     model,
		Depth:     depth,
		Provider:  "claude",
		Status:    StatusPending,
		StartedAt: 1000,
	}
}

func TestOpen_CreatesSchemaIdempotently(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "probe.db")

	s1, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, s1.Close())

	// 第二次打开同一文件要能执行相同 DDL 而不报错。
	s2, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = s2.Close() }()

	id, err := s2.CreateRun(context.Background(), newRun("tier1", "claude-opus-5-5", DepthShallow))
	require.NoError(t, err)
	assert.Positive(t, id)
}

func TestOpen_CreatesParentDirectory(t *testing.T) {
	// 纯 Go sqlite 不自建父目录，首次部署时 data/ 可能不存在。
	path := filepath.Join(t.TempDir(), "nested", "deeper", "probe.db")
	s, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, s.Close())
}

func TestCreateRun_AssignsIDAndPersists(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	r := newRun("tier1", "claude-opus-5-5", DepthDeep)
	id, err := s.CreateRun(ctx, r)
	require.NoError(t, err)
	require.Positive(t, id)
	assert.Equal(t, id, r.ID, "CreateRun 应当回填 ID")

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "tier1", got.TierID)
	assert.Equal(t, "claude-opus-5-5", got.Model)
	assert.Equal(t, DepthDeep, got.Depth)
	assert.Equal(t, StatusPending, got.Status)
}

func TestMarkRunning_RecordsTaskID(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthShallow))
	require.NoError(t, err)

	require.NoError(t, s.MarkRunning(ctx, id, "task-abc"))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusRunning, got.Status)
	assert.Equal(t, "task-abc", got.CCTestTaskID,
		"taskID 必须落库，重启恢复要靠它继续轮询而非重发")
}

func TestCompleteRun_ClassifiesDone(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthShallow))
	require.NoError(t, err)

	res := mustParseResult(t, shallowAttrMatchFixture)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, got.Status)
	assert.Empty(t, got.FailureKind, "成功的任务没有失败类型")
	assert.Equal(t, "attr_match", got.VerdictKey)
	require.NotNil(t, got.TotalScore)
	assert.Equal(t, 100, *got.TotalScore)
	assert.Equal(t, int64(2000), got.FinishedAt)
}

func TestCompleteRun_ClassifiesTargetError(t *testing.T) {
	// Review Focus #5：cctest 正常跑完并如实报告目标站 503，
	// 这是我们的服务有问题（target_error），不是监控系统失效。
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "gpt-6-astra", DepthShallow))
	require.NoError(t, err)

	res := mustParseResult(t, targetErrorFixture)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, got.Status)
	assert.Equal(t, FailureTarget, got.FailureKind,
		"cctest 跑完了，失败来自目标站")
	assert.Contains(t, got.ErrorMessage, "model_not_found")
	assert.Empty(t, got.VerdictKey, "失败的任务没有判定")
}

func TestFailRun_PlatformError(t *testing.T) {
	// 与上一条配对：cctest 自身不可达属于监控失效，与服务质量无关。
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "claude-opus-5-5", DepthShallow))
	require.NoError(t, err)

	require.NoError(t, s.FailRun(ctx, id, FailurePlatform, "cctest 返回 503", 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, got.Status)
	assert.Equal(t, FailurePlatform, got.FailureKind)
	assert.Contains(t, got.ErrorMessage, "503")
}

func TestFailRun_Timeout(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "claude-opus-5-5", DepthDeep))
	require.NoError(t, err)

	require.NoError(t, s.FailRun(ctx, id, FailureTimeout, "超过 15m", 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, FailureTimeout, got.FailureKind)
}

func TestCompleteRun_PersistsShallowAttribution(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthShallow))
	require.NoError(t, err)

	res := mustParseResult(t, shallowAttrMatchFixture)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "attribution", got.Mode)
	assert.Empty(t, got.TokenAuditJSON, "浅测没有 tokenAudit")

	require.NotEmpty(t, got.AttributionJSON)
	var attr map[string]any
	require.NoError(t, json.Unmarshal(got.AttributionJSON, &attr))
	assert.Equal(t, "gpt-6.1-sol", attr["prediction"])
	assert.EqualValues(t, 77, attr["probability"])
	assert.Contains(t, attr, "top")

	require.NotNil(t, got.SwapSuspected,
		"swapSuspected 提取为独立列便于告警查询")
	assert.False(t, *got.SwapSuspected)
}

func TestCompleteRun_PersistsDeepTokenAudit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "claude-opus-5-5", DepthDeep))
	require.NoError(t, err)

	res := mustParseResult(t, deepFullFixture)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)

	var scores map[string]int
	require.NoError(t, json.Unmarshal(got.ScoresJSON, &scores))
	assert.Len(t, scores, 11, "深测应落 11 维")
	assert.Equal(t, 4, scores["signature_proto"])

	require.NotEmpty(t, got.TokenAuditJSON)
	var audit map[string]any
	require.NoError(t, json.Unmarshal(got.TokenAuditJSON, &audit))
	assert.EqualValues(t, 1.84, audit["overallRatio"])

	assert.Equal(t, "anthropic", got.StreamChannel)
	require.NotNil(t, got.LatencyMs)
	assert.Equal(t, 3400, *got.LatencyMs)
}

func TestCompleteRun_AcceptsUnknownVerdictKey(t *testing.T) {
	// Review Focus #2：表上不得有 CHECK 约束或枚举——
	// 未知判定若写入失败，等于丢掉一次已付费的检测结果。
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "claude-opus-5-5", DepthShallow))
	require.NoError(t, err)

	res := mustParseResult(t,
		`{"status":"done","mode":"attribution","verdictKey":"attr_swapped_future","total":0}`)
	require.NoError(t, err)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "attr_swapped_future", got.VerdictKey)
	assert.Equal(t, StatusDone, got.Status)
}

func TestCompleteRun_PersistsRawPayload(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	id, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthShallow))
	require.NoError(t, err)

	res := mustParseResult(t, shallowAttrMatchFixture)
	require.NoError(t, s.CompleteRun(ctx, id, res, 2000))

	got, err := s.RunByID(ctx, id)
	require.NoError(t, err)
	var reparsed map[string]any
	require.NoError(t, json.Unmarshal(got.RawJSON, &reparsed))
	assert.Contains(t, reparsed, "stepStatus", "原文要完整留痕供管理员查证")
}

func TestListInFlight_ReturnsOnlyPendingAndRunning(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	pendingID, err := s.CreateRun(ctx, newRun("tier1", "m-pending", DepthShallow))
	require.NoError(t, err)

	runningID, err := s.CreateRun(ctx, newRun("tier1", "m-running", DepthShallow))
	require.NoError(t, err)
	require.NoError(t, s.MarkRunning(ctx, runningID, "task-run"))

	doneID, err := s.CreateRun(ctx, newRun("tier1", "m-done", DepthShallow))
	require.NoError(t, err)
	require.NoError(t, s.CompleteRun(ctx, doneID, mustParseResult(t, shallowAttrMatchFixture), 2000))

	failedID, err := s.CreateRun(ctx, newRun("tier1", "m-failed", DepthShallow))
	require.NoError(t, err)
	require.NoError(t, s.FailRun(ctx, failedID, FailurePlatform, "boom", 2000))

	got, err := s.ListInFlight(ctx)
	require.NoError(t, err)

	ids := make(map[int64]bool, len(got))
	for _, r := range got {
		ids[r.ID] = true
	}
	assert.True(t, ids[pendingID], "pending 应当返回")
	assert.True(t, ids[runningID], "running 应当返回")
	assert.False(t, ids[doneID], "done 不应返回")
	assert.False(t, ids[failedID], "failed 不应返回")
}

func TestStaleRunningIDs_RespectsCutoff(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	old := newRun("tier1", "m-old", DepthShallow)
	old.StartedAt = 1000
	oldID, err := s.CreateRun(ctx, old)
	require.NoError(t, err)
	require.NoError(t, s.MarkRunning(ctx, oldID, "task-old"))

	fresh := newRun("tier1", "m-fresh", DepthShallow)
	fresh.StartedAt = 5000
	freshID, err := s.CreateRun(ctx, fresh)
	require.NoError(t, err)
	require.NoError(t, s.MarkRunning(ctx, freshID, "task-fresh"))

	got, err := s.StaleRunningIDs(ctx, 3000)
	require.NoError(t, err)
	assert.Contains(t, got, oldID, "早于 cutoff 的 running 是僵尸记录")
	assert.NotContains(t, got, freshID)
}

func TestRunByID_NotFound(t *testing.T) {
	s := openTestStore(t)
	_, err := s.RunByID(context.Background(), 9999)
	require.Error(t, err)
}

func mustParseResult(t *testing.T, raw string) *cctest.CheckResult {
	t.Helper()
	var res cctest.CheckResult
	require.NoError(t, json.Unmarshal([]byte(raw), &res))
	return &res
}
