package controller_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.SqlTemplate{}, &model.SqlExecLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	model.DB = db
	_ = service.LoadAllTemplatesFromDB()
}

func setupTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	sql := r.Group("/api/sql")
	sql.Use(middleware.SqlIPWhitelist())
	sql.POST("/exec", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", 100)
		c.Set("username", "root")
		controller.ExecuteSQL(c)
	})
	sql.POST("/templates", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", 100)
		controller.CreateSqlTemplate(c)
	})
	return r
}

func enableSql() {
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	system_setting.SqlExecMaxRowsHardLimit = 10000
}

func TestExec_DisabledFeature_403(t *testing.T) {
	setupTestDB(t)
	system_setting.SqlExecEnabled = false
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	r := setupTestRouter()

	body := []byte(`{"name":"x","params":{}}`)
	req := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(body))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestExec_TemplateNotFound_404(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	body := []byte(`{"name":"missing","params":{}}`)
	req := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(body))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUpsert_ThenExec_Query_HappyPath(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":       "t.echo",
		"db_op":      "query",
		"sql_text":   "SELECT @x AS v",
		"params":     []map[string]interface{}{{"name": "x", "type": "int", "required": true}},
		"min_role":   10,
		"enabled":    true,
		"max_rows":   10,
		"timeout_ms": 5000,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert want 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	execBody := []byte(`{"name":"t.echo","params":{"x":42}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("exec want 200, got %d body=%s", rec2.Code, rec2.Body.String())
	}

	for i := 0; i < 20; i++ {
		logs, total, err := model.SearchSqlExecLogs(model.SqlExecLogFilter{TemplateName: "t.echo"}, 0, 10)
		if err == nil && total >= 1 && logs[0].Status == model.SqlExecStatusSuccess {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("audit log not written in time")
}

func TestUpsert_RejectsForbiddenKeyword(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":     "bad.drop",
		"db_op":    "exec",
		"sql_text": "DROP TABLE users",
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("DROP 应被拒绝, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestExec_TemplateLevelIPDeny_403(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":        "t.iponly",
		"db_op":       "query",
		"sql_text":    "SELECT 1",
		"params":      []map[string]interface{}{},
		"allowed_ips": []string{"10.0.0.0/8"},
		"enabled":     true,
		"max_rows":    10,
		"timeout_ms":  5000,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert: %d body=%s", rec.Code, rec.Body.String())
	}

	execBody := []byte(`{"name":"t.iponly","params":{}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("template-level IP deny 应 403, got %d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestExec_RowsTruncated(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	sqlText := "WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n < 5) SELECT n FROM c"
	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":       "t.5rows",
		"db_op":      "query",
		"sql_text":   sqlText,
		"params":     []map[string]interface{}{},
		"max_rows":   3,
		"timeout_ms": 5000,
		"enabled":    true,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	r.ServeHTTP(httptest.NewRecorder(), req)

	execBody := []byte(`{"name":"t.5rows","params":{}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req2)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"truncated":true`)) {
		t.Fatalf("应 truncated=true，body=%s", rec.Body.String())
	}
}
