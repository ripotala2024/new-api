package viewer

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/token-portal/internal/upstream"
)

// detailResp 解析 /api/token-detail 响应中本测试关心的字段。
type detailResp struct {
	TokenName         string   `json:"token_name"`
	AutoRoute         bool     `json:"auto_route"`
	SmartRouteEnabled bool     `json:"smart_route_enabled"`
	ModelLimits       []string `json:"model_limits"`
	Groups            []struct {
		Name        string   `json:"name"`
		Rank        int      `json:"rank"`
		Ratio       *float64 `json:"ratio"`
		Description string   `json:"description"`
		Models      []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"models"`
	} `json:"groups"`
}

// newDetailViewer 用单个假站构造 Viewer 并注册路由。
func newDetailViewer(t *testing.T, f *fakeStation) http.Handler {
	t.Helper()
	v := newViewer(t, f)
	mux := http.NewServeMux()
	v.Register(mux)
	return mux
}

func getDetail(t *testing.T, mux http.Handler, token string) detailResp {
	t.Helper()
	rec := postJSON(t, mux, "/api/token-detail", map[string]any{
		"token": token, "station": "s0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("token-detail = %d %s", rec.Code, rec.Body.String())
	}
	var got detailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, rec.Body.String())
	}
	return got
}

func TestTokenDetailGroups(t *testing.T) {
	t.Run("分组按 groups 数组顺序定优先级，并挂上倍率与模型", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7,
				// groups[0] 与 group 一致，即主站 NormalizeGroups 的不变式
				"group":               "vip",
				"groups":              `["vip","default"]`,
				"smart_route_enabled": true,
			},
			groupMetas: map[string]any{
				"vip":     map[string]any{"ratio": 0.35, "desc": "高优先"},
				"default": map[string]any{"ratio": 1.0, "desc": "默认"},
			},
			modelItems: []map[string]any{
				{"model_name": "gpt-4o", "enable_groups": []string{"vip"}},
				{"model_name": "text-embedding-3",
					"enable_groups":            []string{"vip", "default"},
					"supported_endpoint_types": []string{"embeddings"}},
			},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if len(got.Groups) != 2 {
			t.Fatalf("分组数 = %d，want 2: %+v", len(got.Groups), got.Groups)
		}
		if got.Groups[0].Name != "vip" || got.Groups[0].Rank != 1 {
			t.Errorf("首个分组 = %q rank=%d，want vip rank=1", got.Groups[0].Name, got.Groups[0].Rank)
		}
		if got.Groups[1].Name != "default" || got.Groups[1].Rank != 2 {
			t.Errorf("次个分组 = %q rank=%d，want default rank=2", got.Groups[1].Name, got.Groups[1].Rank)
		}
		if got.Groups[0].Ratio == nil || *got.Groups[0].Ratio != 0.35 {
			t.Errorf("vip 倍率 = %v，want 0.35", got.Groups[0].Ratio)
		}
		if got.Groups[0].Description != "高优先" {
			t.Errorf("vip 描述 = %q，want 高优先", got.Groups[0].Description)
		}
		if !got.SmartRouteEnabled {
			t.Error("smart_route_enabled 应为 true")
		}
		if len(got.Groups[0].Models) != 2 {
			t.Errorf("vip 模型数 = %d，want 2: %+v", len(got.Groups[0].Models), got.Groups[0].Models)
		}
		if len(got.Groups[1].Models) != 1 || got.Groups[1].Models[0].Name != "text-embedding-3" {
			t.Errorf("default 模型 = %+v，want 仅 text-embedding-3", got.Groups[1].Models)
		}
		for _, m := range got.Groups[1].Models {
			if m.Name == "text-embedding-3" && m.Type != upstream.ModelTypeEmbedding {
				t.Errorf("text-embedding-3 类型 = %q，want embedding", m.Type)
			}
		}
	})

	t.Run("智能路由关闭时如实下发 false", func(t *testing.T) {
		// 关闭态会让详情页显示「组内耗尽即报错」的警示条，下发错了就是
		// 反向误导用户，故两态都要有断言，不能只测 true。
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip","basic"]`,
				"smart_route_enabled": false,
			},
			groupMetas: map[string]any{
				"vip":   map[string]any{"ratio": 1.0},
				"basic": map[string]any{"ratio": 2.0},
			},
			modelItems: []map[string]any{},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if got.SmartRouteEnabled {
			t.Error("smart_route_enabled 应为 false")
		}
		// 关闭不影响分组列表本身：优先级顺序照常展示
		if len(got.Groups) != 2 {
			t.Fatalf("分组数 = %d，want 2（关闭智能路由不该影响分组列表）", len(got.Groups))
		}
	})

	t.Run("auto 分组不列分组清单，也不拉附属数据", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "auto", "groups": `["auto"]`,
			},
			groupMetas: map[string]any{},
			modelItems: []map[string]any{},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if !got.AutoRoute {
			t.Error("auto_route 应为 true")
		}
		if len(got.Groups) != 0 {
			t.Errorf("auto 分组应不列清单，got %+v", got.Groups)
		}
		if f.groupsHits.Load() != 0 || f.modelsHits.Load() != 0 {
			t.Errorf("auto 分组不应拉附属数据，groups=%d models=%d",
				f.groupsHits.Load(), f.modelsHits.Load())
		}
	})

	t.Run("groups 为空但 group 有值时回退为单分组", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			// 存量数据：早于主站 groups 迁移，只有 group 字段
			tokenExtra: map[string]any{"user_id": 7, "group": "vip"},
			groupMetas: map[string]any{"vip": map[string]any{"ratio": 0.5, "desc": "V"}},
			modelItems: []map[string]any{},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if len(got.Groups) != 1 || got.Groups[0].Name != "vip" || got.Groups[0].Rank != 1 {
			t.Fatalf("应回退为单分组 vip，got %+v", got.Groups)
		}
	})

	t.Run("附属端点失败时分组仍列出，倍率与模型降级", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip"]`,
			},
			// 两个附属端点都返回 500
			groupMetas: nil,
			modelItems: nil,
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if len(got.Groups) != 1 || got.Groups[0].Name != "vip" {
			t.Fatalf("分组应仍然列出，got %+v", got.Groups)
		}
		if got.Groups[0].Ratio != nil {
			t.Errorf("倍率应降级为 nil，got %v", got.Groups[0].Ratio)
		}
		if len(got.Groups[0].Models) != 0 {
			t.Errorf("模型应降级为空，got %+v", got.Groups[0].Models)
		}
	})

	t.Run("分组元信息按令牌所有者 uid 查询，不用管理员 uid", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			// 站点配的管理员 UID 是 1（见 newViewer），所有者是 42
			tokenExtra: map[string]any{
				"user_id": 42, "group": "vip", "groups": `["vip"]`,
			},
			groupMetas: map[string]any{"vip": map[string]any{"ratio": 1.0}},
			modelItems: []map[string]any{},
		}
		getDetail(t, newDetailViewer(t, f), "abc")

		gotPath, _ := f.gotUserPath.Load().(string)
		if gotPath != "/api/user/42/groups" {
			t.Errorf("分组查询路径 = %q，want /api/user/42/groups", gotPath)
		}
	})

	t.Run("令牌级模型白名单收窄分组可用模型", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip"]`,
				"model_limits_enabled": true,
				"model_limits":         "gpt-4o, claude-3",
			},
			groupMetas: map[string]any{"vip": map[string]any{"ratio": 1.0}},
			modelItems: []map[string]any{
				{"model_name": "gpt-4o", "enable_groups": []string{"vip"}},
				{"model_name": "gpt-3.5", "enable_groups": []string{"vip"}},
			},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if len(got.ModelLimits) != 2 {
			t.Errorf("model_limits = %v，want 2 项", got.ModelLimits)
		}
		// gpt-3.5 在分组内但不在白名单，应被滤掉
		if len(got.Groups[0].Models) != 1 || got.Groups[0].Models[0].Name != "gpt-4o" {
			t.Errorf("白名单应只留 gpt-4o，got %+v", got.Groups[0].Models)
		}
	})

	t.Run("同一模型出现在多个分组时各自归位", func(t *testing.T) {
		// pricing 每条模型带自己的 enable_groups，一个模型可挂多个分组。
		// 停用模型与规则模型展开由主站在生成 pricing 时处理完，门户不再判 status。
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip","basic"]`,
			},
			groupMetas: map[string]any{
				"vip":   map[string]any{"ratio": 1.0},
				"basic": map[string]any{"ratio": 2.0},
			},
			modelItems: []map[string]any{
				{"model_name": "shared", "enable_groups": []string{"vip", "basic"}},
				{"model_name": "vip-only", "enable_groups": []string{"vip"}},
			},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		byName := map[string][]string{}
		for _, g := range got.Groups {
			for _, m := range g.Models {
				byName[g.Name] = append(byName[g.Name], m.Name)
			}
		}
		if len(byName["vip"]) != 2 {
			t.Errorf("vip 应有 shared 与 vip-only，got %v", byName["vip"])
		}
		if len(byName["basic"]) != 1 || byName["basic"][0] != "shared" {
			t.Errorf("basic 应只有 shared，got %v", byName["basic"])
		}
	})

	t.Run("同一分组内重复模型名去重", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip"]`,
			},
			groupMetas: map[string]any{"vip": map[string]any{"ratio": 1.0}},
			modelItems: []map[string]any{
				{"model_name": "dup", "enable_groups": []string{"vip"}},
				{"model_name": "dup", "enable_groups": []string{"vip"}},
			},
		}
		got := getDetail(t, newDetailViewer(t, f), "abc")

		if len(got.Groups[0].Models) != 1 {
			t.Errorf("重复模型应去重，got %+v", got.Groups[0].Models)
		}
	})

	t.Run("二次请求命中缓存，不重复打上游", func(t *testing.T) {
		f := &fakeStation{
			wantKey: "abc",
			tokenExtra: map[string]any{
				"user_id": 7, "group": "vip", "groups": `["vip"]`,
			},
			groupMetas: map[string]any{"vip": map[string]any{"ratio": 1.0}},
			modelItems: []map[string]any{},
		}
		mux := newDetailViewer(t, f)
		getDetail(t, mux, "abc")
		g1, m1 := f.groupsHits.Load(), f.modelsHits.Load()
		if g1 < 1 || m1 < 1 {
			t.Fatalf("首次应打附属端点，groups=%d models=%d", g1, m1)
		}

		getDetail(t, mux, "abc")
		if g2, m2 := f.groupsHits.Load(), f.modelsHits.Load(); g2 != g1 || m2 != m1 {
			t.Errorf("二次应命中缓存，groups %d→%d models %d→%d", g1, g2, m1, m2)
		}
	})
}

func TestTokenDetailValidation(t *testing.T) {
	t.Run("缺令牌回 400", func(t *testing.T) {
		mux := newDetailViewer(t, &fakeStation{wantKey: "abc"})
		rec := postJSON(t, mux, "/api/token-detail", map[string]any{"token": ""})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("= %d，want 400", rec.Code)
		}
	})

	t.Run("令牌查不到回 401", func(t *testing.T) {
		mux := newDetailViewer(t, &fakeStation{wantKey: "abc"})
		rec := postJSON(t, mux, "/api/token-detail", map[string]any{"token": "wrong"})
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("= %d，want 401: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestGroupsListOrdering 直接测 upstream 的解析规则，覆盖 handler 之外的边界。
func TestGroupsListOrdering(t *testing.T) {
	cases := []struct {
		name string
		row  upstream.TokenRow
		want []string
	}{
		{
			name: "保序去重",
			row:  upstream.TokenRow{Group: "a", Groups: `["a","b","a",""]`},
			want: []string{"a", "b"},
		},
		{
			name: "group 不在数组内时补到首位",
			row:  upstream.TokenRow{Group: "z", Groups: `["a","b"]`},
			want: []string{"z", "a", "b"},
		},
		{
			name: "非法 JSON 时退回 group",
			row:  upstream.TokenRow{Group: "a", Groups: `{oops`},
			want: []string{"a"},
		},
		{
			name: "auto 返回空",
			row:  upstream.TokenRow{Group: "auto", Groups: `["auto","x"]`},
			want: nil,
		},
		{
			name: "全空",
			row:  upstream.TokenRow{},
			want: []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.row.GroupsList()
			if len(got) != len(tc.want) {
				t.Fatalf("= %v，want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("= %v，want %v", got, tc.want)
				}
			}
		})
	}
}
