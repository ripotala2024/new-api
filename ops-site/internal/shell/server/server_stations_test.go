package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// TestStationsEndpoint 验证根级 /api/stations 返回站点 {id,name} 列表，且不泄露 SK。
func TestStationsEndpoint(t *testing.T) {
	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内站", BaseURL: "https://cn", SK: "sk-CN-SECRET", UID: 1},
		{ID: "us", Name: "国外站", BaseURL: "https://us", SK: "sk-US-SECRET", UID: 2},
	}, "cn")

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:      m,
		AdminUser: "ops",
		AdminPass: "pw",
		Deps:      shell.Deps{Stations: reg},
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stations", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName,
		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "sk-CN-SECRET") || strings.Contains(body, "sk-US-SECRET") {
		t.Fatalf("response leaked SK: %s", body)
	}
	var out struct {
		Stations []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"stations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Stations) != 2 {
		t.Fatalf("want 2 stations, got %d", len(out.Stations))
	}
	if out.Stations[0].ID != "cn" || out.Stations[0].Name != "国内站" {
		t.Errorf("station[0] = %+v, want {cn,国内站}", out.Stations[0])
	}
}

// TestStationsEndpointRequiresAuth 验证未登录访问 /api/stations 被重定向到 /login。
func TestStationsEndpointRequiresAuth(t *testing.T) {
	reg := station.New([]station.Station{{ID: "cn", Name: "国内站"}}, "cn")
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:      m,
		AdminUser: "ops",
		AdminPass: "pw",
		Deps:      shell.Deps{Stations: reg},
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stations", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
		t.Fatalf("code=%d loc=%q, want 302 /login", rec.Code, rec.Header().Get("Location"))
	}
}
