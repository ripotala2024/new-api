package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func TestSqlIPWhitelist_AllowsListedIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"1.2.3.0/24"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:12345"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_RejectsUnlistedIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"1.2.3.0/24"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "9.9.9.9:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_FailsClosedWhenDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = false
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled feature should 403, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_RejectsEmptyWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{} // 空白名单 = 全拒
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty whitelist should 403, got %d", rec.Code)
	}
}
