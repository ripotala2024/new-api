package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUIAssets_ServesIndex(t *testing.T) {
	h := UIAssets()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	h.ServeHTTP(rr, r)
	if rr.Code != 200 {
		t.Fatalf("code = %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "benchmark · token") {
		t.Errorf("body missing title")
	}
	if !strings.Contains(rr.Header().Get("Content-Type"), "html") {
		t.Errorf("content-type = %s", rr.Header().Get("Content-Type"))
	}
}

// 防止首页路由跟 /api/* 冲突
func TestServer_RootServesUI(t *testing.T) {
	srv := &Server{uiAssets: UIAssets()}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	mux := http.NewServeMux()
	mux.Handle("/", srv.uiAssets)
	mux.ServeHTTP(rr, r)
	if rr.Code != 200 {
		t.Fatalf("code = %d", rr.Code)
	}
}
