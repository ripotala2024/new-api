package sqltpl

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

func newTestHandler(baseURL string) *Handler {
	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内站", BaseURL: baseURL, SK: "sk-cn"},
	}, "cn")
	return New(reg)
}

func TestListPassesThrough(t *testing.T) {
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sql/templates" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"name":"channels_list_all"}]}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list?station=cn", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "channels_list_all") {
		t.Errorf("body not passed through: %s", rec.Body.String())
	}
}

func TestToggleProxiesToMain(t *testing.T) {
	var gotMethod, gotPath string
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.Toggle(rec, httptest.NewRequest(http.MethodPatch, "/api/toggle?station=cn&name=channels_list_all", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if gotMethod != http.MethodPatch || gotPath != "/api/sql/templates/channels_list_all/toggle" {
		t.Errorf("got %s %s", gotMethod, gotPath)
	}
}

func TestUpstream5xxMapsTo502(t *testing.T) {
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list?station=cn", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d, want 502", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"station":"cn"`) || !strings.Contains(body, `"code":"500"`) {
		t.Errorf("error not normalized: %s", body)
	}
}

func TestStationFallbackToDefault(t *testing.T) {
	var hit bool
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	// 不带 station 参数，应回退默认站 cn
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list", nil))
	if rec.Code != http.StatusOK || !hit {
		t.Fatalf("code=%d hit=%v, want 200/true", rec.Code, hit)
	}
}
