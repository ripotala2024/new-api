package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// stubServer 记录收到的请求，便于断言"只轮询不重发"这类次数契约。
type stubServer struct {
	mu        sync.Mutex
	postCount int32
	getCount  int32
	postBody  map[string]any

	// getResponses 按调用序返回；超出长度后重复最后一个。
	getResponses []stubResponse
	postResponse stubResponse

	// postResponses 非空时按调用序返回（超出长度后重复最后一个），
	// 优先于 postResponse。测"前几次发起失败、之后恢复"要靠它。
	postResponses []stubResponse
}

type stubResponse struct {
	status int
	body   string
}

func (s *stubServer) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			n := int(atomic.AddInt32(&s.postCount, 1))
			raw, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			body := map[string]any{}
			_ = json.Unmarshal(raw, &body)
			s.postBody = body
			s.mu.Unlock()
			writeStub(w, s.postResponseFor(n))
			return
		}
		n := int(atomic.AddInt32(&s.getCount, 1))
		idx := n - 1
		if idx >= len(s.getResponses) {
			idx = len(s.getResponses) - 1
		}
		if idx < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeStub(w, s.getResponses[idx])
	}
}

func writeStub(w http.ResponseWriter, r stubResponse) {
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(r.body))
}

// postResponseFor 返回第 n 次（从 1 起）发起请求的响应。
func (s *stubServer) postResponseFor(n int) stubResponse {
	if len(s.postResponses) == 0 {
		return s.postResponse
	}
	if n > len(s.postResponses) {
		n = len(s.postResponses)
	}
	return s.postResponses[n-1]
}

func (s *stubServer) posts() int { return int(atomic.LoadInt32(&s.postCount)) }
func (s *stubServer) gets() int  { return int(atomic.LoadInt32(&s.getCount)) }

func (s *stubServer) lastPostBody() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.postBody
}

// runnerFixture 把 runner 及其依赖装配好，时间可控。
type runnerFixture struct {
	runner *Runner
	store  *store.Store
	stub   *stubServer
	now    *atomic.Int64
}

func newRunnerFixture(t *testing.T, stub *stubServer, tweak func(*config.Config)) *runnerFixture {
	t.Helper()

	srv := httptest.NewServer(stub.handler())
	t.Cleanup(srv.Close)

	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		TargetURL: "https://api.example.com",
		CCTest: config.CCTestConfig{
			APIKey:       "cct-test",
			BaseURL:      srv.URL,
			PollInterval: time.Millisecond,
			TaskTimeout:  2 * time.Second,
			MaxRetries:   2,
		},
		DefaultModels: []string{"claude-opus-5-5"},
		Tiers: []config.Tier{
			{ID: "tier1", Name: "1 档", SK: "sk-tier1"},
		},
		Schedule: config.ScheduleConfig{Concurrency: 1},
	}
	if tweak != nil {
		tweak(cfg)
	}

	now := &atomic.Int64{}
	now.Store(1000)

	client := cctest.New(cfg.CCTest.BaseURL, cfg.CCTest.APIKey, srv.Client())
	r := NewRunner(client, st, liveOf(cfg), slog.New(slog.DiscardHandler))
	r.now = func() int64 { return now.Load() }
	r.sleep = func(context.Context, time.Duration) error { return nil }

	return &runnerFixture{runner: r, store: st, stub: stub, now: now}
}

func TestRunOnce_HappyPath(t *testing.T) {
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{
			{body: runningFixture},
			{body: shallowAttrMatchFixture},
		},
	}
	f := newRunnerFixture(t, stub, nil)

	require.NoError(t, f.runner.RunOnce(context.Background(), "tier1", "gpt-6.1-sol", store.DepthShallow))

	assert.Equal(t, 1, stub.posts(), "一次检测只发起一次")
	assert.GreaterOrEqual(t, stub.gets(), 2, "轮询到终态")

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, store.StatusDone, runs[0].Status)
	assert.Equal(t, "task-1", runs[0].CCTestTaskID)
	assert.Equal(t, "attr_match", runs[0].VerdictKey)
}

func TestRunOnce_SendsResolvedProvider(t *testing.T) {
	// GPT 模型必须带 provider=codex。不传会让 cctest 按 claude 流程测，
	// 结果全部失真且不报错。
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{{body: shallowAttrMatchFixture}},
	}
	f := newRunnerFixture(t, stub, nil)

	require.NoError(t, f.runner.RunOnce(context.Background(), "tier1", "gpt-6.1-sol", store.DepthShallow))
	assert.Equal(t, "codex", stub.lastPostBody()["provider"])
	assert.Equal(t, "https://api.example.com", stub.lastPostBody()["url"])
	assert.Equal(t, "sk-tier1", stub.lastPostBody()["apiKey"])
}

// checkTokenUsage 跟随 schedule.deep.check_token_usage 而非恒为 true：
// 当前线上配置关掉了它（倍率/缓存命中不在关注范围），若这里回归成硬编码，
// 每次深测会白跑一轮 token 审计请求。
func TestRunOnce_PassesDepthFlags(t *testing.T) {
	cases := []struct {
		name            string
		depth           string
		checkTokenUsage bool
		wantKeys        map[string]bool // 期望出现且为 true 的键
		unwantedKeys    []string        // 期望完全不出现的键
	}{
		{
			name:         "浅测只带 attributionOnly",
			depth:        store.DepthShallow,
			wantKeys:     map[string]bool{"attributionOnly": true},
			unwantedKeys: []string{"checkTokenUsage"},
		},
		{
			name:            "深测开启 token 审计",
			depth:           store.DepthDeep,
			checkTokenUsage: true,
			wantKeys:        map[string]bool{"checkTokenUsage": true},
			unwantedKeys:    []string{"attributionOnly"},
		},
		{
			// omitempty 让 false 不出现在请求体里，等价于不请求审计
			name:            "深测关闭 token 审计时两个标记都不出现",
			depth:           store.DepthDeep,
			checkTokenUsage: false,
			wantKeys:        nil,
			unwantedKeys:    []string{"attributionOnly", "checkTokenUsage"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubServer{
				postResponse: stubResponse{body: `{"taskId":"task-1"}`},
				getResponses: []stubResponse{{body: shallowAttrMatchFixture}},
			}
			f := newRunnerFixture(t, stub, func(c *config.Config) {
				c.Schedule.Deep.CheckTokenUsage = tc.checkTokenUsage
			})
			require.NoError(t, f.runner.RunOnce(context.Background(), "tier1", "claude-opus-5-5", tc.depth))

			body := stub.lastPostBody()
			for key, want := range tc.wantKeys {
				assert.Equal(t, want, body[key], "%s 应当设置 %s", tc.name, key)
			}
			for _, key := range tc.unwantedKeys {
				_, exists := body[key]
				assert.False(t, exists, "%s 不应出现 %s", tc.name, key)
			}
		})
	}
}

func TestRunOnce_PlatformErrorOnPostFailure(t *testing.T) {
	stub := &stubServer{
		postResponse: stubResponse{status: http.StatusInternalServerError, body: `{"error":"boom"}`},
	}
	f := newRunnerFixture(t, stub, nil)

	err := f.runner.RunOnce(context.Background(), "tier1", "claude-opus-5-5", store.DepthShallow)
	require.Error(t, err)

	// 两层重试相乘，且都必须有上限——无预算控制会把"某档 sk 失效"放大成
	// 持续烧钱。外层 1+platformRetryMax 次整检测，每次内含 1+MaxRetries
	// 次发起尝试。
	assert.Equal(t, (1+platformRetryMax)*3, stub.posts(),
		"外层重试 × 发起重试，两者都要有上限")

	// 每次尝试各落一行：一次尝试就是一个独立的 cctest 任务，复用同一行
	// 会让"这个组合失败过几次"在历史上消失。
	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1+platformRetryMax)
	for i, run := range runs {
		assert.Equal(t, store.StatusFailed, run.Status, "第 %d 条", i)
		assert.Equal(t, store.FailurePlatform, run.FailureKind, "第 %d 条", i)
	}
}

func TestRunOnce_TargetErrorFromCCTest(t *testing.T) {
	// 与上一条配对：cctest 跑完并转述目标站错误 → target_error。
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{{body: targetErrorFixture}},
	}
	f := newRunnerFixture(t, stub, nil)

	require.NoError(t, f.runner.RunOnce(context.Background(), "tier1", "gpt-6-astra", store.DepthShallow))

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, store.StatusFailed, runs[0].Status)
	assert.Equal(t, store.FailureTarget, runs[0].FailureKind,
		"cctest 平台正常，失败来自我们的站")
	assert.Contains(t, runs[0].ErrorMessage, "model_not_found")
}

func TestRunOnce_TimeoutMarksFailed(t *testing.T) {
	// 桩永远返 running：必须靠 task_timeout 止损，不能无限轮询。
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"task-1"}`},
		getResponses: []stubResponse{{body: runningFixture}},
	}
	f := newRunnerFixture(t, stub, func(c *config.Config) {
		c.CCTest.TaskTimeout = 5 * time.Second
	})
	// 每次 sleep 推进虚拟时钟，让超时在有限次轮询后到达。
	f.runner.sleep = func(context.Context, time.Duration) error {
		f.now.Add(2)
		return nil
	}

	err := f.runner.RunOnce(context.Background(), "tier1", "claude-opus-5-5", store.DepthDeep)
	require.Error(t, err)

	runs, err := f.store.AllRuns(context.Background(), 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, store.StatusFailed, runs[0].Status)
	assert.Equal(t, store.FailureTimeout, runs[0].FailureKind)
}

func TestResume_PollsWithoutReposting(t *testing.T) {
	// Review Focus #3：credit 已扣，重发等于白烧一次钱。
	stub := &stubServer{
		getResponses: []stubResponse{{body: shallowAttrMatchFixture}},
	}
	f := newRunnerFixture(t, stub, nil)
	ctx := context.Background()

	r := &store.Run{
		TierID: "tier1", Model: "gpt-6.1-sol", Depth: store.DepthShallow,
		Provider: "codex", Status: store.StatusPending, StartedAt: 999,
	}
	id, err := f.store.CreateRun(ctx, r)
	require.NoError(t, err)
	require.NoError(t, f.store.MarkRunning(ctx, id, "task-inflight"))

	require.NoError(t, f.runner.Resume(ctx))

	assert.Zero(t, stub.posts(), "恢复绝不能重新发起检测")
	assert.Positive(t, stub.gets(), "应当继续轮询已有 taskId")

	got, err := f.store.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, store.StatusDone, got.Status)
}

func TestResume_ExpiredTaskIDFinalizesAsPlatformError(t *testing.T) {
	stub := &stubServer{
		getResponses: []stubResponse{
			{status: http.StatusNotFound, body: `{"error":"Task not found"}`},
		},
	}
	f := newRunnerFixture(t, stub, nil)
	ctx := context.Background()

	id, err := f.store.CreateRun(ctx, &store.Run{
		TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthShallow,
		Status: store.StatusPending, StartedAt: 999,
	})
	require.NoError(t, err)
	require.NoError(t, f.store.MarkRunning(ctx, id, "task-gone"))

	require.NoError(t, f.runner.Resume(ctx))

	got, err := f.store.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, store.StatusFailed, got.Status,
		"不能留永久 running 的僵尸记录")
	assert.Equal(t, store.FailurePlatform, got.FailureKind)
}

func TestResume_CleansStaleRunning(t *testing.T) {
	// 上次进程被 kill 留下的悬挂记录：started_at 远早于 task_timeout。
	stub := &stubServer{getResponses: []stubResponse{{body: runningFixture}}}
	f := newRunnerFixture(t, stub, func(c *config.Config) {
		c.CCTest.TaskTimeout = 10 * time.Second
	})
	f.now.Store(100_000)
	ctx := context.Background()

	id, err := f.store.CreateRun(ctx, &store.Run{
		TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthDeep,
		Status: store.StatusPending, StartedAt: 1,
	})
	require.NoError(t, err)
	require.NoError(t, f.store.MarkRunning(ctx, id, "task-zombie"))

	require.NoError(t, f.runner.Resume(ctx))

	got, err := f.store.RunByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, store.StatusFailed, got.Status)
	assert.Equal(t, store.FailureTimeout, got.FailureKind)
	assert.Zero(t, stub.posts())
}

func TestResume_NoInFlightIsNoOp(t *testing.T) {
	stub := &stubServer{}
	f := newRunnerFixture(t, stub, nil)
	require.NoError(t, f.runner.Resume(context.Background()))
	assert.Zero(t, stub.posts())
	assert.Zero(t, stub.gets())
}

func TestRunOnce_RejectsUnknownTier(t *testing.T) {
	stub := &stubServer{}
	f := newRunnerFixture(t, stub, nil)
	err := f.runner.RunOnce(context.Background(), "nope", "claude-opus-5-5", store.DepthShallow)
	require.Error(t, err)
	assert.Zero(t, stub.posts(), "未知档位不该花 credit")
}

func TestRunOnce_RejectsUnclassifiableModel(t *testing.T) {
	stub := &stubServer{}
	f := newRunnerFixture(t, stub, nil)
	err := f.runner.RunOnce(context.Background(), "tier1", "gemini-2-pro", store.DepthShallow)
	require.Error(t, err)
	assert.Zero(t, stub.posts(), "无法定出 provider 时不该发起检测")
}
