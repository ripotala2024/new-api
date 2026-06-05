package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestNoRouteFallback 覆盖三类未注册路径：
//   - /api/* 必须 404 JSON（避免 e2e 探针 / 前端把 SPA HTML 误读为成功）
//   - SPA 路径返回 200 HTML 兜底
//   - 已注册的 API 路径正常处理（正向对照）
func TestNoRouteFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/known", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"code":    "route_not_found",
				"message": "no route: " + c.Request.Method + " " + c.Request.URL.Path,
			})
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte("<!doctype html>"))
	})

	cases := []struct {
		path     string
		wantCode int
		wantCT   string
	}{
		{"/api/v1/known", http.StatusOK, "application/json"},
		{"/api/v1/missing", http.StatusNotFound, "application/json"},
		{"/api/foo/bar", http.StatusNotFound, "application/json"},
		{"/dashboard", http.StatusOK, "text/html"},
		{"/some/spa/route", http.StatusOK, "text/html"},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != c.wantCode {
			t.Errorf("%s: code=%d want=%d", c.path, w.Code, c.wantCode)
		}
		if !strings.Contains(w.Header().Get("Content-Type"), c.wantCT) {
			t.Errorf("%s: content-type=%q want contains %q", c.path, w.Header().Get("Content-Type"), c.wantCT)
		}
	}
}
