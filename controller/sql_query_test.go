package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// TestExecuteRawQueryRejectsWriteAndDisabled 验证开关关闭 + 写语句均被拒。
func TestExecuteRawQueryRejectsWriteAndDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 开关关闭：403。
	system_setting.SqlExecEnabled = true
	system_setting.SqlQueryPassthroughEnabled = false
	rec := doRawQuery(t, `SELECT 1`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled code=%d, want 403", rec.Code)
	}

	// 开关开启 + 写语句：400（护栏拦截，不触达 DB）。
	system_setting.SqlQueryPassthroughEnabled = true
	rec = doRawQuery(t, `DELETE FROM users`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("write stmt code=%d, want 400", rec.Code)
	}
	// 多语句：400。
	rec = doRawQuery(t, `SELECT 1; DROP TABLE users`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("multi stmt code=%d, want 400", rec.Code)
	}
}

func doRawQuery(t *testing.T, sql string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.POST("/api/sql/query", ExecuteRawQuery)
	req := httptest.NewRequest(http.MethodPost, "/api/sql/query",
		strings.NewReader(`{"sql":`+jsonString(sql)+`}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func jsonString(s string) string {
	b, _ := common.Marshal(s)
	return string(b)
}
