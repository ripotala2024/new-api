package shell

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestServicesAPI(t *testing.T) {
	cfg := &config.Config{
		Port: "3003",
		Stations: []config.Station{{
			ID: "zy", Name: "智源", BaseURL: "https://zy.example.com",
			SK: "sk-admin-secret", UID: 1,
		}},
		Services: []config.Service{{
			ID: "image-mcp", Title: "生图服务",
			URL: "https://image.example.com", Icon: "palette",
		}},
	}

	h := New(cfg, testLogger())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/services", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d，want 200", rec.Code)
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q，want application/json", ct)
	}

	var body struct {
		Items []map[string]string `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 JSON 失败: %v\nbody=%s", err, rec.Body.String())
	}
	if len(body.Items) != 1 {
		t.Fatalf("items 长度 = %d，want 1", len(body.Items))
	}
	item := body.Items[0]
	if item["id"] != "image-mcp" {
		t.Errorf("id = %q，want image-mcp", item["id"])
	}
	if item["title"] != "生图服务" {
		t.Errorf("title = %q，want 生图服务", item["title"])
	}
	if item["url"] != "https://image.example.com" {
		t.Errorf("url = %q，want https://image.example.com", item["url"])
	}
	if item["icon"] != "palette" {
		t.Errorf("icon = %q，want palette", item["icon"])
	}

	raw := rec.Body.String()
	if strings.Contains(raw, "sk-admin-secret") {
		t.Error("响应不得包含管理员 SK")
	}
	if strings.Contains(raw, "SK") || strings.Contains(strings.ToLower(raw), `"sk"`) {
		// 字段名也不该泄露站点密钥字段
		t.Error("响应不得包含 stations 的 SK 字段")
	}
}

func TestBrandAPI(t *testing.T) {
	cfg := &config.Config{
		Port:     "3003",
		Stations: []config.Station{{ID: "zy", Name: "智源", BaseURL: "https://zy.example.com", SK: "sk-admin-secret", UID: 1}},
		Brand: config.Brand{
			Company: "测试公司", Short: "测司", Product: "测试门户",
			Tagline: "副标", HeroTitle: "主\n标", HeroSubtitle: "左副",
			Copyright: "版权主体",
		},
	}
	h := New(cfg, testLogger())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/brand", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d，want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v", err)
	}
	if body["company"] != "测试公司" || body["product"] != "测试门户" {
		t.Errorf("body=%v", body)
	}
	if body["copyright"] != "版权主体" {
		t.Errorf("copyright=%q", body["copyright"])
	}
	if body["hero_title"] != "主\n标" {
		t.Errorf("hero_title=%q", body["hero_title"])
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "sk-admin-secret") {
		t.Error("品牌接口不得泄露 SK")
	}
}

func TestServicesAPIEmpty(t *testing.T) {
	cfg := &config.Config{
		Port:     "3003",
		Stations: []config.Station{{ID: "zy", Name: "智源", BaseURL: "https://zy.example.com", SK: "sk-x", UID: 1}},
		Services: []config.Service{},
	}
	h := New(cfg, testLogger())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/services", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d，want 200", rec.Code)
	}
	var body struct {
		Items []map[string]string `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 JSON 失败: %v", err)
	}
	if body.Items == nil || len(body.Items) != 0 {
		t.Errorf("空配置 items = %#v，want 空数组", body.Items)
	}
}

// TestShellRoutes 锁住路由注册与匹配。
//
// ServeMux 的模式冲突只在注册时 panic，编译期查不出来 —— 曾因 "GET /" 与
// 不限方法的 "/api/" 并存而启动即崩，故此处必须有覆盖。
func TestShellRoutes(t *testing.T) {
	cfg := &config.Config{
		Port:     "3003",
		Stations: []config.Station{{ID: "zy", Name: "智源", BaseURL: "https://zy.example.com", SK: "sk-x", UID: 1}},
		Services: nil,
	}

	var h http.Handler
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("路由注册 panic: %v", r)
			}
		}()
		h = New(cfg, testLogger())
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
		// 已注册的门户接口
		{http.MethodGet, "/api/services", http.StatusOK, false},
		// 首页模板路由
		{http.MethodGet, "/prd-index.html", http.StatusOK, true},
	}

	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))

		if rec.Code != c.wantCode {
			t.Errorf("%s %s → %d，want %d", c.method, c.path, rec.Code, c.wantCode)
		}
		isHTML := strings.Contains(rec.Header().Get("Content-Type"), "text/html")
		if isHTML != c.wantHTML {
			t.Errorf("%s %s → HTML=%v，want %v (ct=%q body=%q)",
				c.method, c.path, isHTML, c.wantHTML, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
}
