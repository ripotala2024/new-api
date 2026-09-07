package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
	"github.com/QuantumNous/new-api/token-portal/internal/upstream"
)

// fakeStation 是一个假业务站：只实现令牌搜索，按 wantKey 决定是否命中。
// hits 记录被访问次数，用于断言查找顺序与「命中即停」。
type fakeStation struct {
	wantKey string // 与之相等的 token 参数才算命中；空表示永不命中
	status  int    // 命中时返回的令牌状态，0 视为 1（启用）
	fail    bool   // true 时返回 500，模拟站点故障
	hits    atomic.Int32

	// --- 以下仅详情接口用到 ---

	// tokenExtra 合并进命中令牌行，用于给 groups / smart_route_enabled 等赋值
	tokenExtra map[string]any
	// groupMetas 是 /api/user/:id/groups 的 data；nil 表示该端点返回失败
	groupMetas map[string]any
	// modelItems 是 /api/pricing 返回的条目；nil 表示该端点返回失败
	modelItems []map[string]any
	// groupsHits / modelsHits 记录两个附属端点被访问次数
	groupsHits atomic.Int32
	modelsHits atomic.Int32
	// wantUserID 非 0 时断言 /api/user/:id/groups 收到的 id
	gotUserPath atomic.Value
}

func (f *fakeStation) start(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/api/token/all/search", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "boom")
			return
		}
		items := []map[string]any{}
		if f.wantKey != "" && r.URL.Query().Get("token") == f.wantKey {
			status := f.status
			if status == 0 {
				status = tokenStatusEnabled
			}
			row := map[string]any{
				"id": 1, "name": "tok-" + f.wantKey, "status": status,
				"username": "u@example.com", "remain_quota": 1000,
			}
			for k, val := range f.tokenExtra {
				row[k] = val
			}
			items = append(items, row)
		}
		writeEnvelope(w, map[string]any{"total": len(items), "items": items})
	})

	// 分组元信息：order 与 data 平级，刻意还原主站的信封外字段
	mux.HandleFunc("/api/user/", func(w http.ResponseWriter, r *http.Request) {
		f.groupsHits.Add(1)
		f.gotUserPath.Store(r.URL.Path)
		if f.groupMetas == nil {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "no groups")
			return
		}
		order := make([]string, 0, len(f.groupMetas))
		for k := range f.groupMetas {
			order = append(order, k)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true, "data": f.groupMetas, "order": order,
		})
	})

	mux.HandleFunc("/api/pricing", func(w http.ResponseWriter, _ *http.Request) {
		f.modelsHits.Add(1)
		if f.modelItems == nil {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "no pricing")
			return
		}
		// pricing 一次性全量返回，data 直接是数组，无分页
		writeEnvelope(w, f.modelItems)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func writeEnvelope(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

// newViewer 用若干假站构造 Viewer，站点 id 依次为 s0、s1…（顺序即优先级）。
func newViewer(t *testing.T, fakes ...*fakeStation) *Viewer {
	t.Helper()
	stations := make([]config.Station, 0, len(fakes))
	for i, f := range fakes {
		srv := f.start(t)
		stations = append(stations, config.Station{
			ID:      "s" + string(rune('0'+i)),
			Name:    "站点" + string(rune('0'+i)),
			BaseURL: srv.URL,
			SK:      "sk-admin",
			UID:     1,
		})
	}
	return New(stations, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestLocate(t *testing.T) {
	t.Run("命中第二站：第一站未命中时继续往后找", func(t *testing.T) {
		s0 := &fakeStation{} // 永不命中
		s1 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0, s1)

		got, err := v.locate(context.Background(), "abc", "")
		if err != nil {
			t.Fatalf("locate 失败: %v", err)
		}
		if got.station.ID != "s1" {
			t.Errorf("命中站点 = %q，want s1", got.station.ID)
		}
		if got.token.Name != "tok-abc" {
			t.Errorf("令牌名 = %q，want tok-abc", got.token.Name)
		}
	})

	t.Run("命中即停：首站命中后不再访问后续站点", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		s1 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0, s1)

		if _, err := v.locate(context.Background(), "abc", ""); err != nil {
			t.Fatalf("locate 失败: %v", err)
		}
		if n := s1.hits.Load(); n != 0 {
			t.Errorf("首站已命中，后续站点仍被访问 %d 次", n)
		}
	})

	t.Run("preferred 优先：直接命中缓存站，不碰其他站", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		s1 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0, s1)

		got, err := v.locate(context.Background(), "abc", "s1")
		if err != nil {
			t.Fatalf("locate 失败: %v", err)
		}
		if got.station.ID != "s1" {
			t.Errorf("命中站点 = %q，want s1（preferred 应排首位）", got.station.ID)
		}
		if n := s0.hits.Load(); n != 0 {
			t.Errorf("preferred 已命中，s0 仍被访问 %d 次", n)
		}
	})

	t.Run("preferred 无效时退回声明顺序", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0)

		got, err := v.locate(context.Background(), "abc", "nonexistent")
		if err != nil {
			t.Fatalf("locate 失败: %v", err)
		}
		if got.station.ID != "s0" {
			t.Errorf("命中站点 = %q，want s0", got.station.ID)
		}
	})

	t.Run("故障站不阻断：跳过故障站仍能在后续站命中", func(t *testing.T) {
		s0 := &fakeStation{fail: true}
		s1 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0, s1)

		got, err := v.locate(context.Background(), "abc", "")
		if err != nil {
			t.Fatalf("locate 失败: %v", err)
		}
		if got.station.ID != "s1" {
			t.Errorf("命中站点 = %q，want s1", got.station.ID)
		}
	})

	t.Run("全站故障回上游错误，而非令牌不存在", func(t *testing.T) {
		// 这一条是关键：若把「主站全挂」报成「令牌无效」，用户会反复核对
		// 令牌白折腾，看不出是服务端问题。
		v := newViewer(t, &fakeStation{fail: true}, &fakeStation{fail: true})

		_, err := v.locate(context.Background(), "abc", "")
		if err == nil {
			t.Fatal("期望报错，实际成功")
		}
		if errors.Is(err, errTokenNotFound) {
			t.Error("全站故障被误报为「令牌不存在」，应回上游错误")
		}
		var ue *upstream.Error
		if !errors.As(err, &ue) {
			t.Errorf("错误类型 = %T，want *upstream.Error", err)
		}
	})

	t.Run("所有站都查不到时报令牌不存在", func(t *testing.T) {
		v := newViewer(t, &fakeStation{}, &fakeStation{})

		_, err := v.locate(context.Background(), "abc", "")
		if !errors.Is(err, errTokenNotFound) {
			t.Errorf("err = %v，want errTokenNotFound", err)
		}
	})

	t.Run("空令牌直接报不存在，不发任何请求", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0)

		if _, err := v.locate(context.Background(), "   ", ""); !errors.Is(err, errTokenNotFound) {
			t.Errorf("err = %v，want errTokenNotFound", err)
		}
		if n := s0.hits.Load(); n != 0 {
			t.Errorf("空令牌仍发出 %d 次上游请求", n)
		}
	})
}

func TestTokenBlockedReason(t *testing.T) {
	cases := []struct {
		status  int
		blocked bool
	}{
		{tokenStatusEnabled, false},
		{tokenStatusDisabled, true},
		{tokenStatusExpired, true},
		{tokenStatusExhaust, true},
		{99, true}, // 未知状态按不可用处理，避免放行异常令牌
	}
	for _, c := range cases {
		msg, blocked := tokenBlockedReason(upstream.TokenRow{Status: c.status})
		if blocked != c.blocked {
			t.Errorf("status=%d blocked=%v，want %v", c.status, blocked, c.blocked)
		}
		if blocked && msg == "" {
			t.Errorf("status=%d 被拦截但无提示文案", c.status)
		}
	}
}

func TestLookupTimeout(t *testing.T) {
	// 单站至少给足一站的预算；站点很多时不得无上限增长，否则前端长时间挂起。
	one := New([]config.Station{{ID: "a"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if got := one.lookupTimeout(); got < 15e9 {
		t.Errorf("单站预算 = %v，want >= 15s", got)
	}

	many := make([]config.Station, 20)
	v := New(many, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if got := v.lookupTimeout(); got > 60e9 {
		t.Errorf("20 站预算 = %v，want <= 60s 上限", got)
	}
}

// TestRegister 确认业务 API 注册不 panic，且只挂 login/overview/logs。
// SPA / API 404 覆盖迁至 shell.TestShellRoutes。
func TestRegister(t *testing.T) {
	v := newViewer(t, &fakeStation{})
	mux := http.NewServeMux()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Register panic: %v", r)
			}
		}()
		v.Register(mux)
	}()

	// 已注册的 POST 不应 404（会进 handler，因缺 body 可能 400）
	for _, path := range []string{"/api/login", "/api/overview", "/api/logs"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if rec.Code == http.StatusNotFound {
			t.Errorf("POST %s → 404，Register 应已挂载", path)
		}
	}
}

// TestClampRange 锁住时间区间归一。自定义区间来自客户端，过宽或倒置的输入
// 会让主站聚合查询扫过量数据，必须在服务端收窄。
func TestClampRange(t *testing.T) {
	const day = int64(24 * 3600)
	now := time.Now().Unix()

	t.Run("两端为空表示不设边界", func(t *testing.T) {
		s, e := clampRange(0, 0)
		if s != 0 || e != 0 {
			t.Errorf("clampRange(0,0) = (%d,%d)，want (0,0)", s, e)
		}
	})

	t.Run("只给下界时补当前时间为上界", func(t *testing.T) {
		start := now - 3*day
		s, e := clampRange(start, 0)
		if s != start {
			t.Errorf("下界 = %d，want %d", s, start)
		}
		if e < now {
			t.Errorf("上界 = %d，want >= %d", e, now)
		}
	})

	t.Run("上下界倒置时交换", func(t *testing.T) {
		s, e := clampRange(now, now-7*day)
		if s >= e {
			t.Errorf("倒置未纠正: (%d,%d)", s, e)
		}
	})

	t.Run("跨度超上限时收窄", func(t *testing.T) {
		start := now - 5*365*day
		s, e := clampRange(start, now)
		if s != start {
			t.Errorf("下界被改动 = %d，want %d", s, start)
		}
		wantEnd := start + int64(maxRangeDays)*day
		if e != wantEnd {
			t.Errorf("上界 = %d，want %d（起点 + %d 天）", e, wantEnd, maxRangeDays)
		}
	})

	t.Run("正常区间原样返回", func(t *testing.T) {
		start, end := now-7*day, now
		s, e := clampRange(start, end)
		if s != start || e != end {
			t.Errorf("正常区间被改动: (%d,%d)，want (%d,%d)", s, e, start, end)
		}
	})
}

// queryFake 是覆盖 TokenSearch / status / log/stat / log list 的假主站。
// 各路径独立计数，用于断言缓存 HIT 时不再打上游。
type queryFake struct {
	wantKey  string
	failLog  bool // true 时 log 相关接口 500，用于「错误不缓存」
	omitDept bool // true 时令牌不带 dept_name，模拟未挂部门
	search   atomic.Int32
	status   atomic.Int32
	stat     atomic.Int32
	list     atomic.Int32
}

func (f *queryFake) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "/api/token/all/search"):
			f.search.Add(1)
			items := []map[string]any{}
			if f.wantKey != "" && r.URL.Query().Get("token") == f.wantKey {
				row := map[string]any{
					"id": 1, "name": "tok-" + f.wantKey, "status": tokenStatusEnabled,
					"username": "u@example.com", "remain_quota": 1000, "used_quota": 200,
				}
				if !f.omitDept {
					row["dept_name"] = "研发一部"
				}
				items = append(items, row)
			}
			writeUpstreamOK(w, map[string]any{"total": len(items), "items": items})
		case strings.Contains(path, "/api/status"):
			f.status.Add(1)
			writeUpstreamOK(w, map[string]any{
				"quota_display_type":     "USD",
				"quota_per_unit":         500000,
				"custom_currency_symbol": "$",
			})
		case strings.Contains(path, "/api/log/stat"):
			f.stat.Add(1)
			if f.failLog {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "stat boom")
				return
			}
			writeUpstreamOK(w, map[string]any{
				"total": 3, "quota": 1500, "success_count": 2, "failed_count": 1,
				"rpm": 1, "tpm": 10, "use_time_avg": 100, "use_time_p95": 200, "frt_avg": 50,
			})
		case strings.Contains(path, "/api/log"):
			f.list.Add(1)
			if f.failLog {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "log boom")
				return
			}
			writeUpstreamOK(w, map[string]any{
				"total": 1,
				"items": []map[string]any{{
					"id": 9, "type": 2, "created_at": 1, "model_name": "gpt",
					"quota": 100, "prompt_tokens": 10, "completion_tokens": 20,
					"token_id": 1, "is_stream": false, "content": "ok",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeUpstreamOK(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

func newQueryViewer(t *testing.T, f *queryFake) *Viewer {
	t.Helper()
	srv := f.start(t)
	return New([]config.Station{{
		ID: "s0", Name: "站0", BaseURL: srv.URL, SK: "sk-admin", UID: 1,
	}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func postJSON(t *testing.T, mux http.Handler, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)
	return rec
}

func TestQueryResponseCache(t *testing.T) {
	t.Run("overview 二次命中不打上游", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		body := map[string]any{
			"token": "abc", "station": "s0",
			"model_name": "", "start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		rec1 := postJSON(t, mux, "/api/overview", body)
		if rec1.Code != http.StatusOK {
			t.Fatalf("第一次 overview = %d %s", rec1.Code, rec1.Body.String())
		}
		s1, st1, n1 := f.search.Load(), f.status.Load(), f.stat.Load()
		if s1 < 1 || n1 < 1 {
			t.Fatalf("MISS 应打 search/stat，got search=%d status=%d stat=%d", s1, st1, n1)
		}

		rec2 := postJSON(t, mux, "/api/overview", body)
		if rec2.Code != http.StatusOK {
			t.Fatalf("第二次 overview = %d", rec2.Code)
		}
		if f.search.Load() != s1 || f.status.Load() != st1 || f.stat.Load() != n1 {
			t.Fatalf("HIT 后上游计数增加: search %d→%d status %d→%d stat %d→%d",
				s1, f.search.Load(), st1, f.status.Load(), n1, f.stat.Load())
		}
		if rec1.Body.String() != rec2.Body.String() {
			t.Fatal("缓存 body 与首次不一致")
		}
	})

	t.Run("logs 二次命中不打上游", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		body := map[string]any{
			"token": "abc", "station": "s0",
			"page": 1, "page_size": 20, "type": 2,
			"model_name": "", "start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		rec1 := postJSON(t, mux, "/api/logs", body)
		if rec1.Code != http.StatusOK {
			t.Fatalf("第一次 logs = %d %s", rec1.Code, rec1.Body.String())
		}
		s1, l1 := f.search.Load(), f.list.Load()
		if s1 < 1 || l1 < 1 {
			t.Fatalf("MISS 应打 search/list，got search=%d list=%d", s1, l1)
		}
		rec2 := postJSON(t, mux, "/api/logs", body)
		if rec2.Code != http.StatusOK {
			t.Fatalf("第二次 logs = %d", rec2.Code)
		}
		if f.search.Load() != s1 || f.list.Load() != l1 {
			t.Fatalf("HIT 后上游计数增加: search %d→%d list %d→%d",
				s1, f.search.Load(), l1, f.list.Load())
		}
	})

	t.Run("不同 model 不共享 overview 缓存", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		b1 := map[string]any{"token": "abc", "station": "s0", "model_name": "gpt", "start_timestamp": int64(100), "end_timestamp": int64(200)}
		if postJSON(t, mux, "/api/overview", b1).Code != http.StatusOK {
			t.Fatal("overview gpt 失败")
		}
		afterFirst := f.stat.Load()
		b2 := map[string]any{"token": "abc", "station": "s0", "model_name": "claude", "start_timestamp": int64(100), "end_timestamp": int64(200)}
		if postJSON(t, mux, "/api/overview", b2).Code != http.StatusOK {
			t.Fatal("overview claude 失败")
		}
		if f.stat.Load() <= afterFirst {
			t.Fatal("不同 model 应再次打 LogStat")
		}
	})

	t.Run("不同 page 不共享 logs 缓存", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		b1 := map[string]any{
			"token": "abc", "station": "s0", "page": 1, "page_size": 20, "type": 2,
			"start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		if postJSON(t, mux, "/api/logs", b1).Code != http.StatusOK {
			t.Fatal("logs p1 失败")
		}
		after := f.list.Load()
		b2 := map[string]any{
			"token": "abc", "station": "s0", "page": 2, "page_size": 20, "type": 2,
			"start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		if postJSON(t, mux, "/api/logs", b2).Code != http.StatusOK {
			t.Fatal("logs p2 失败")
		}
		if f.list.Load() <= after {
			t.Fatal("不同 page 应再次打 LogList")
		}
	})

	t.Run("logs 上游错误不缓存", func(t *testing.T) {
		f := &queryFake{wantKey: "abc", failLog: true}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		body := map[string]any{
			"token": "abc", "station": "s0", "page": 1, "page_size": 20, "type": 2,
			"start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		rec := postJSON(t, mux, "/api/logs", body)
		if rec.Code == http.StatusOK {
			t.Fatalf("期望失败，got 200 %s", rec.Body.String())
		}
		list1 := f.list.Load()
		_ = postJSON(t, mux, "/api/logs", body)
		if f.list.Load() <= list1 {
			t.Fatal("错误响应不应被缓存，第二次仍应打 LogList")
		}
	})

	t.Run("TTL 过期后回源", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		v.cache = newResponseCache(30*time.Millisecond, 32)
		mux := http.NewServeMux()
		v.Register(mux)

		body := map[string]any{
			"token": "abc", "station": "s0",
			"model_name": "", "start_timestamp": int64(100), "end_timestamp": int64(200),
		}
		if postJSON(t, mux, "/api/overview", body).Code != http.StatusOK {
			t.Fatal("首次 overview 失败")
		}
		s1 := f.search.Load()
		time.Sleep(50 * time.Millisecond)
		if postJSON(t, mux, "/api/overview", body).Code != http.StatusOK {
			t.Fatal("过期后 overview 失败")
		}
		if f.search.Load() <= s1 {
			t.Fatal("过期后应再次 TokenSearch")
		}
	})
}

// TestOverviewOwnerAndDept 锁定概览下发令牌归属：owner 来自主站 username，
// dept 来自管理员视图回填的 dept_name（未挂部门时为空串，由前端显示 —）。
func TestOverviewOwnerAndDept(t *testing.T) {
	t.Run("透传所有者与所属部门", func(t *testing.T) {
		f := &queryFake{wantKey: "abc"}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		rec := postJSON(t, mux, "/api/overview", map[string]any{"token": "abc", "station": "s0"})
		if rec.Code != http.StatusOK {
			t.Fatalf("overview = %d %s", rec.Code, rec.Body.String())
		}
		var got struct {
			Owner string `json:"owner"`
			Dept  string `json:"dept"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Owner != "u@example.com" {
			t.Fatalf("owner = %q，want u@example.com", got.Owner)
		}
		if got.Dept != "研发一部" {
			t.Fatalf("dept = %q，want 研发一部", got.Dept)
		}
	})

	t.Run("主站未回 dept_name 时为空串", func(t *testing.T) {
		f := &queryFake{wantKey: "abc", omitDept: true}
		v := newQueryViewer(t, f)
		mux := http.NewServeMux()
		v.Register(mux)

		rec := postJSON(t, mux, "/api/overview", map[string]any{"token": "abc", "station": "s0"})
		if rec.Code != http.StatusOK {
			t.Fatalf("overview = %d", rec.Code)
		}
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got["dept"] != "" {
			t.Fatalf("dept = %v，缺失时应为空串", got["dept"])
		}
	})
}
