package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// 实测响应体形状（2026-10-20，tier1）：顶层 data/object/success，
// 每项 id/object/created/owned_by/supported_endpoint_types。
const realShapeBody = `{
  "object": "list",
  "success": true,
  "data": [
    {"id": "gpt-6.1-sol", "object": "model", "created": 1792486051,
     "owned_by": "openai", "supported_endpoint_types": ["openai"]},
    {"id": "claude-opus-5-5", "object": "model", "created": 1792486051,
     "owned_by": "anthropic", "supported_endpoint_types": ["anthropic", "openai"]},
    {"id": "text-embedding-3-small", "object": "model", "created": 1792486051,
     "owned_by": "openai", "supported_endpoint_types": ["openai"]},
    {"id": "mog-3", "object": "model", "created": 1792486051,
     "owned_by": "openai", "supported_endpoint_types": ["openai"]}
  ]
}`

// 可用性候选的协议必须恒非空，哪怕质量侧归类不出。
//
// 这是回归测试：此前配置页的可用性段借用 Provider 字段渲染，把 gemini /
// deepseek / glm 等实测探得通的模型标成"无法归类 provider"，看着像不可用。
// 协议一旦出现空值，那个误导就会从前端的兜底逻辑里重新长出来。
func TestFetchGroups_ProtoAlwaysResolvedEvenWhenProviderIsNot(t *testing.T) {
	body := `{"object":"list","success":true,"data":[
		{"id":"gemini-3.8-flash"},{"id":"deepseek-v4-pro"},{"id":"glm-5.3"},
		{"id":"text-embedding-3-small"},{"id":"claude-opus-5-5"},{"id":"gpt-6.1-sol"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	got := New(srv.URL, srv.Client()).FetchGroups(context.Background(),
		[]config.Group{{ID: "tier1-g4", SK: "sk-g4"}})
	require.Len(t, got, 1)
	require.Empty(t, got[0].Error)
	require.Len(t, got[0].Models, 6)

	wantProto := map[string]string{
		"claude-opus-5-5":        "anthropic",
		"gpt-6.1-sol":            "responses",
		"gemini-3.8-flash":       "chat_completions",
		"deepseek-v4-pro":        "chat_completions",
		"glm-5.3":                "chat_completions",
		"text-embedding-3-small": "chat_completions",
	}
	for _, m := range got[0].Models {
		assert.Equal(t, wantProto[m.ID], m.Proto, "模型 %s 的探针协议", m.ID)
		assert.NotEmpty(t, m.Proto, "协议不得为空：兼容端点是兜底，任何模型都有协议可走")
	}

	// 同一份清单里，质量侧该归类不出的仍然归类不出——两个字段互不影响。
	byID := make(map[string]Model, len(got[0].Models))
	for _, m := range got[0].Models {
		byID[m.ID] = m
	}
	assert.Empty(t, byID["gemini-3.8-flash"].Provider)
	assert.Empty(t, byID["glm-5.3"].Provider)
	assert.Equal(t, config.ProviderClaude, byID["claude-opus-5-5"].Provider)
}

func tiers(ids ...string) []config.Tier {
	out := make([]config.Tier, 0, len(ids))
	for _, id := range ids {
		out = append(out, config.Tier{ID: id, SK: "sk-" + id})
	}
	return out
}

func TestFetch_ParsesRealShapeAndClassifiesProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		// 凭据走 header，且必须是该档自己的 sk。
		assert.Equal(t, "Bearer sk-tier1", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(realShapeBody))
	}))
	defer srv.Close()

	got := New(srv.URL, srv.Client()).Fetch(context.Background(), tiers("tier1"))
	require.Len(t, got, 1)
	require.Empty(t, got[0].Error)

	// 按 ID 排序，两套归类各自独立：
	//   Provider（质量侧）归类不出时留空，但不丢弃该项——运维可以用
	//     名字@provider 把它配上去；
	//   Proto（可用性侧）恒非空，归类不出的走 OpenAI 兼容端点。
	// mog-3 与 text-embedding 两项同时体现这两条：质量侧配不了，
	// 可用性侧探得通。
	assert.Equal(t, []Model{
		{ID: "claude-opus-5-5", Provider: config.ProviderClaude, Proto: "anthropic"},
		{ID: "gpt-6.1-sol", Provider: config.ProviderCodex, Proto: "responses"},
		{ID: "mog-3", Proto: "chat_completions"},
		{ID: "text-embedding-3-small", Proto: "chat_completions"},
	}, got[0].Models)
}

func TestFetch_PerTierIsolation(t *testing.T) {
	// 一档拉不到不该让其他档的候选消失——这是"候选只是提示"的直接后果。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer sk-tier2" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Invalid token"}`))
			return
		}
		_, _ = w.Write([]byte(realShapeBody))
	}))
	defer srv.Close()

	got := New(srv.URL, srv.Client()).Fetch(context.Background(), tiers("tier1", "tier2", "tier3"))
	require.Len(t, got, 3)

	assert.Empty(t, got[0].Error)
	assert.NotEmpty(t, got[0].Models)

	assert.Equal(t, "目标站返回 401", got[1].Error)
	assert.Empty(t, got[1].Models, "失败档的 Models 必须为空，不能回半截清单")

	assert.Empty(t, got[2].Error)
	assert.NotEmpty(t, got[2].Models)
}

func TestFetch_ErrorMessageOmitsResponseBody(t *testing.T) {
	// 错因回给前端，不该把目标站的响应体原文带出去。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream sk-leak-canary exhausted"}}`))
	}))
	defer srv.Close()

	got := New(srv.URL, srv.Client()).Fetch(context.Background(), tiers("tier1"))
	require.Len(t, got, 1)
	assert.Equal(t, "目标站返回 503", got[0].Error)
	assert.NotContains(t, got[0].Error, "sk-leak-canary")
}

func TestFetch_BadJSONIsAnErrorNotEmptyList(t *testing.T) {
	// 空清单与"拉取失败"在前端是两种展示：前者说明该档真没模型，后者该
	// 退回手输。两者不能混。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html>502 Bad Gateway</html>`))
	}))
	defer srv.Close()

	got := New(srv.URL, srv.Client()).Fetch(context.Background(), tiers("tier1"))
	require.Len(t, got, 1)
	assert.Equal(t, "响应不是预期的 JSON 结构", got[0].Error)
}

func TestFetch_CachesPerTierUntilTTL(t *testing.T) {
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&hits, 1)
		_, _ = w.Write([]byte(realShapeBody))
	}))
	defer srv.Close()

	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	f := New(srv.URL, srv.Client())
	f.nowFn = func() time.Time { return now }

	f.Fetch(context.Background(), tiers("tier1", "tier2"))
	f.Fetch(context.Background(), tiers("tier1", "tier2"))
	assert.Equal(t, int64(2), atomic.LoadInt64(&hits), "缓存期内重复打开配置页不该再打目标站")

	now = now.Add(cacheTTL)
	f.Fetch(context.Background(), tiers("tier1", "tier2"))
	assert.Equal(t, int64(4), atomic.LoadInt64(&hits), "到期后应重新拉取")
}

func TestFetch_CachesFailureToo(t *testing.T) {
	// 目标站挂着时，每次开配置页都重试一遍只会让页面卡在超时上。
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	f := New(srv.URL, srv.Client())
	first := f.Fetch(context.Background(), tiers("tier1"))
	second := f.Fetch(context.Background(), tiers("tier1"))

	assert.Equal(t, int64(1), atomic.LoadInt64(&hits))
	assert.Equal(t, first[0].Error, second[0].Error)
	assert.NotEmpty(t, second[0].Error)
}

func TestInvalidate_ForcesRefetch(t *testing.T) {
	// 改了某档 sk 之后还拿旧 sk 的候选，会让人以为改动没生效。
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&hits, 1)
		_, _ = w.Write([]byte(realShapeBody))
	}))
	defer srv.Close()

	f := New(srv.URL, srv.Client())
	f.Fetch(context.Background(), tiers("tier1"))
	f.Invalidate()
	f.Fetch(context.Background(), tiers("tier1"))

	assert.Equal(t, int64(2), atomic.LoadInt64(&hits))
}

func TestFetch_TrailingSlashInTargetURL(t *testing.T) {
	// probe.yaml 里的 target_url 可能带尾斜杠，拼出 //v1/models 会 404。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		_, _ = w.Write([]byte(realShapeBody))
	}))
	defer srv.Close()

	got := New(srv.URL+"/", srv.Client()).Fetch(context.Background(), tiers("tier1"))
	require.Len(t, got, 1)
	assert.Empty(t, got[0].Error)
}
