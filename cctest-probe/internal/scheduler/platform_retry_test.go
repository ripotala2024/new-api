package scheduler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 「未测到（检测平台不可用）」的自动重发契约。
//
// 守的是两件相反的事：platform_error 是数据空洞，必须重发才能补上；而
// target_error / timeout 是确定结论，重发只会白烧 credit（每次尝试都扣
// 1 credit + 目标站 token）。判据必须是失败分类，不能是"失败了就重试"。

// recordSleeps 把 sleep 换成只记录时长、不真等的版本，用于断言退避节奏。
func recordSleeps(f *runnerFixture) *[]time.Duration {
	var waits []time.Duration
	f.runner.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return &waits
}

// platformWaits 从全部 sleep 中滤出外层重试的等待（>= 30s）。
//
// 内层 startWithRetry 的秒级退避（1s/2s）与轮询间隔也走同一个 sleep，
// 混在一起断言不出外层节奏。
func platformWaits(all []time.Duration) []time.Duration {
	var out []time.Duration
	for _, d := range all {
		if d >= platformRetryBase {
			out = append(out, d)
		}
	}
	return out
}

func TestRunOnce_RetriesPlatformErrorWithBackoff(t *testing.T) {
	// 发起一直 5xx：外层重试到上限，退避从 30 秒起指数增长。
	stub := &stubServer{
		postResponse: stubResponse{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
	}
	f := newRunnerFixture(t, stub, nil)
	waits := recordSleeps(f)

	err := f.runner.RunOnce(context.Background(), "tier1", "claude-opus-5-5", store.DepthShallow)
	require.Error(t, err)

	// 30s → 60s → 120s。固定间隔对付不了平台整体故障，而 1-2 秒后重发
	// 只会撞上同一个故障窗口。
	assert.Equal(t,
		[]time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second},
		platformWaits(*waits))
}

func TestRunOnce_RecoversWhenPlatformComesBack(t *testing.T) {
	// 这是整个改动的目的：第一次整检测彻底失败（内层 3 次发起全撞 5xx），
	// 退避 30 秒后重发成功，于是这个组合最终有数据，而不是在看板上留一个
	// 「未测到」。
	//
	// 前 3 个 5xx 是刻意的：内层 startWithRetry 本身就会发 1+MaxRetries=3
	// 次，只放 1-2 个失败的话内层自己就恢复了，外层这一层根本不会被触发，
	// 测不到要测的东西。
	stub := &stubServer{
		postResponses: []stubResponse{
			{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
			{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
			{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
			{body: `{"taskId":"task-recovered"}`},
		},
		getResponses: []stubResponse{{body: shallowAttrMatchFixture}},
	}
	f := newRunnerFixture(t, stub, nil)
	waits := recordSleeps(f)

	require.NoError(t, f.runner.RunOnce(
		context.Background(), "tier1", "claude-opus-5-5", store.DepthShallow))

	// 只退避一次就恢复了，不该把剩下两次重试也用掉。
	assert.Equal(t, []time.Duration{30 * time.Second}, platformWaits(*waits))
	assert.Equal(t, 4, stub.posts(), "内层 3 次 + 外层重发 1 次")

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 2, "每次整检测尝试各落一行")

	// AllRuns 按时间倒序：首条是重发成功的那次。
	assert.Equal(t, store.StatusDone, runs[0].Status, "恢复后必须留下一条成功记录")
	assert.Equal(t, "attr_match", runs[0].VerdictKey,
		"页面要读到判定，否则仍显示「未测到」，重试就白做了")
	// 失败那次要留痕：那是判断平台是否稳定的依据。
	assert.Equal(t, store.FailurePlatform, runs[1].FailureKind)
}

func TestRunOnce_DoesNotRetryTargetError(t *testing.T) {
	// target_error 是 cctest 跑完并报告目标站有问题——那正是我们要发现的
	// 结论，不是数据空洞。重发它等于为一个已知答案反复付费，还会把一次
	// 真实异常在历史上刷成好几条。
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{{body: targetErrorFixture}},
	}
	f := newRunnerFixture(t, stub, nil)
	waits := recordSleeps(f)

	require.NoError(t, f.runner.RunOnce(
		context.Background(), "tier1", "claude-opus-5-5", store.DepthDeep))

	assert.Equal(t, 1, stub.posts(), "target_error 不得重发")
	assert.Empty(t, platformWaits(*waits), "不该有外层退避")

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, store.FailureTarget, runs[0].FailureKind)
}

func TestRunOnce_DoesNotRetryTimeout(t *testing.T) {
	// timeout 是 cctest 接了任务但 15 分钟没出结果。credit 已扣，
	// 而重发大概率同样超时——那是把一次失败变成四次付费的失败。
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{{body: runningFixture}},
	}
	f := newRunnerFixture(t, stub, nil)
	// 每次 sleep 推进时钟，让 task_timeout(2s) 很快到。
	f.runner.sleep = func(_ context.Context, _ time.Duration) error {
		f.now.Add(2)
		return nil
	}

	err := f.runner.RunOnce(context.Background(), "tier1", "claude-opus-5-5", store.DepthDeep)
	require.Error(t, err)

	assert.Equal(t, 1, stub.posts(), "timeout 不得重发")

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, store.FailureTimeout, runs[0].FailureKind)
}

func TestRunOnce_DoesNotRetryConfigError(t *testing.T) {
	// 配置错误（provider 归类不出）重试一万次也不会变好，且它在花钱之前
	// 就被拦住，重试只是白等 3.5 分钟。
	stub := &stubServer{postResponse: stubResponse{body: `{"taskId":"task-1"}`}}
	f := newRunnerFixture(t, stub, nil)
	waits := recordSleeps(f)

	err := f.runner.RunOnce(context.Background(), "tier1", "text-embedding-3-small", store.DepthDeep)
	require.Error(t, err)

	assert.Zero(t, stub.posts(), "配置错误不得发起任何请求")
	assert.Empty(t, platformWaits(*waits))
}

func TestRunOnce_RetryRespectsCancelledContext(t *testing.T) {
	// 关停时正在退避等待的重试必须能被打断，否则优雅关停要等 3.5 分钟。
	// 已落库的失败记录保持原样，不被改写。
	stub := &stubServer{
		postResponse: stubResponse{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
	}
	f := newRunnerFixture(t, stub, nil)

	ctx, cancel := context.WithCancel(context.Background())
	// 第一次外层退避时取消：此时已有一条 platform_error 落库。
	f.runner.sleep = func(c context.Context, d time.Duration) error {
		if d >= platformRetryBase {
			cancel()
			return c.Err()
		}
		return nil
	}

	err := f.runner.RunOnce(ctx, "tier1", "claude-opus-5-5", store.DepthShallow)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1, "取消不得产生额外尝试")
	assert.Equal(t, store.FailurePlatform, runs[0].FailureKind)
}

func TestRunOnce_RetriesTaskNotFound(t *testing.T) {
	// taskID 在 cctest 侧已不存在：credit 已扣但结果取不回来，是实打实的
	// 数据空洞。按用户选择一律重试（不按扣费状态分叉）。
	stub := &stubServer{
		postResponses: []stubResponse{
			{body: `{"taskId":"task-gone"}`},
			{body: `{"taskId":"task-ok"}`},
		},
		getResponses: []stubResponse{
			{status: http.StatusNotFound, body: `{"error":"task not found"}`},
			{body: shallowAttrMatchFixture},
		},
	}
	f := newRunnerFixture(t, stub, nil)
	recordSleeps(f)

	require.NoError(t, f.runner.RunOnce(
		context.Background(), "tier1", "claude-opus-5-5", store.DepthShallow))

	assert.Equal(t, 2, stub.posts(), "404 应触发一次重发")

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.Equal(t, store.StatusDone, runs[0].Status, "重发后拿到结果")
	assert.Equal(t, store.FailurePlatform, runs[1].FailureKind, "首次的失败要留痕")
}
