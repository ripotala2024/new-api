package viewer

import (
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
}

func (f *fakeStation) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			items = append(items, map[string]any{
				"id": 1, "name": "tok-" + f.wantKey, "status": status,
				"username": "u@example.com", "remain_quota": 1000,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data":    map[string]any{"total": len(items), "items": items},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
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

// TestRoutes 锁住路由注册与匹配。
//
// ServeMux 的模式冲突只在注册时 panic，编译期查不出来 —— 曾因 "GET /" 与
// 不限方法的 "/api/" 并存而启动即崩，故此处必须有覆盖。
func TestRoutes(t *testing.T) {
	v := newViewer(t, &fakeStation{})

	var mux *http.ServeMux
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("路由注册 panic: %v", r)
			}
		}()
		mux = v.Routes()
	}()

	cases := []struct {
		method, path string
		wantCode     int
		wantHTML     bool
	}{
		// SPA 兜底：非 API 的 GET 都回 index.html
		{http.MethodGet, "/", http.StatusOK, true},
		{http.MethodGet, "/dashboard", http.StatusOK, true},
		{http.MethodGet, "/anything", http.StatusOK, true},
		// 未注册的 API 路径必须 404，且不能是 HTML
		{http.MethodGet, "/api/nope", http.StatusNotFound, false},
		{http.MethodPost, "/api/nope", http.StatusNotFound, false},
		{http.MethodGet, "/api/login", http.StatusNotFound, false}, // login 只收 POST
	}

	for _, c := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))

		if rec.Code != c.wantCode {
			t.Errorf("%s %s → %d，want %d", c.method, c.path, rec.Code, c.wantCode)
		}
		isHTML := strings.Contains(rec.Header().Get("Content-Type"), "text/html")
		if isHTML != c.wantHTML {
			t.Errorf("%s %s → HTML=%v，want %v", c.method, c.path, isHTML, c.wantHTML)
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
		if span := e - s; span > int64(maxRangeDays)*day {
			t.Errorf("跨度 = %d 天，want <= %d 天", span/day, maxRangeDays)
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
