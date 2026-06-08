package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
)

func doLoginDefaults(t *testing.T, cfg *config.Config) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/dev/login-defaults", loginDefaultsHandler(cfg))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/dev/login-defaults", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var body struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false, want true")
	}
	return body.Data
}

func TestLoginDefaults_DevReturnsBootstrapValues(t *testing.T) {
	cfg := &config.Config{
		Mode:                 "dev",
		AdminTokenBootstrap:  "dev-token-abc",
		AdminUserIdBootstrap: "1",
		MainStationURL:       "http://localhost:3000",
	}
	data := doLoginDefaults(t, cfg)

	if data["token"] != "dev-token-abc" {
		t.Errorf("token = %v, want dev-token-abc", data["token"])
	}
	if data["uid"] != "1" {
		t.Errorf("uid = %v, want 1", data["uid"])
	}
	if data["mainStationURL"] != "http://localhost:3000" {
		t.Errorf("mainStationURL = %v, want http://localhost:3000", data["mainStationURL"])
	}
}

func TestLoginDefaults_NonDevReturnsEmpty(t *testing.T) {
	for _, mode := range []string{"prod", "release", ""} {
		cfg := &config.Config{
			Mode:                 mode,
			AdminTokenBootstrap:  "secret-token-should-not-leak",
			AdminUserIdBootstrap: "1",
			MainStationURL:       "http://localhost:3000",
		}
		data := doLoginDefaults(t, cfg)

		if data["token"] != "" {
			t.Errorf("mode=%q token leaked: %v", mode, data["token"])
		}
		if data["uid"] != "" {
			t.Errorf("mode=%q uid = %v, want empty", mode, data["uid"])
		}
		if data["mainStationURL"] != "" {
			t.Errorf("mode=%q mainStationURL = %v, want empty", mode, data["mainStationURL"])
		}
	}
}
