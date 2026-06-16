package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// authedGet 带合法 cookie 发 GET，返回响应。
func authedGet(t *testing.T, ts *httptest.Server, m *auth.Manager, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: m.Sign("ops", time.Now().Add(time.Hour))})
	// 不自动跟随重定向，便于断言 302。
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestNavAPIListsEnabledFeatures(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}, fakeFeature{id: "report"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/nav")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/nav status = %d", resp.StatusCode)
	}
	var nav []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Path  string `json:"path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&nav); err != nil {
		t.Fatal(err)
	}
	if len(nav) != 1 {
		t.Fatalf("nav len = %d, want 1 (只列启用的)", len(nav))
	}
	if nav[0].ID != "channel" || nav[0].Path != "/f/channel/" {
		t.Errorf("nav[0] = %+v, want channel /f/channel/", nav[0])
	}
}

func TestStationsAPIListsStations(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内总站"}, {ID: "us", Name: "国外总站"},
	}, "cn")
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
		Deps:        shell.Deps{Stations: reg},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/stations")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/stations status = %d", resp.StatusCode)
	}
	var out struct {
		Stations []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"stations"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Stations) != 2 || out.Stations[0].ID != "cn" || out.Stations[1].ID != "us" {
		t.Errorf("stations = %+v, want cn,us", out.Stations)
	}
}

func TestRootRedirectsToFirstFeature(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("/ status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/f/channel/" {
		t.Errorf("/ redirect = %q, want /f/channel/", loc)
	}
}
