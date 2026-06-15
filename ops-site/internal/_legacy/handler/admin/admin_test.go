package adminhandler

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/admin/health"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

const testMasterKey = "test-master-key-32-bytes!!!!!!!!"

func setupTest(t *testing.T) *Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.AuditLog{}, &opsdb.CronRunHistory{}, &secret.Entry{}); err != nil {
		t.Fatal(err)
	}
	audit.Init(db)

	secretMgr := secret.New(db, []byte(testMasterKey))
	cfg := &config.Config{MainStationURL: "http://test"}

	// 重置 health 包状态
	health.MarkHealthy(health.SourceStartupProbe)

	return New(db, secretMgr, cfg)
}

// T1: sync 端点 — 普通 admin（uid=2）→ 200 {synced:false, reason:"skipped:not_root_admin"}
func TestSyncToken_NotRootAdmin(t *testing.T) {
	h := setupTest(t)

	body := map[string]string{"token": "test-token", "userId": "2"}
	bodyJSON, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/admin/sync-mainstation-token", bytes.NewReader(bodyJSON))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("id", 2)
	c.Set("role", 10)

	h.SyncMainStationToken(c)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp syncTokenResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Synced {
		t.Errorf("expected synced=false for uid=2")
	}
	if resp.Reason != "skipped:not_root_admin" {
		t.Errorf("expected reason='skipped:not_root_admin', got '%s'", resp.Reason)
	}
}

// T3: sync 端点 — uid=1 + token 与 secret 不同 → 200 {synced:true, reason:"updated"}
func TestSyncToken_UpdateSuccess(t *testing.T) {
	h := setupTest(t)

	h.secretMgr.Set(nil, "mainstation_admin_token", "old-token")

	newToken := "new-token-32-chars-xxxxxxxxx"
	body := map[string]string{"token": newToken, "userId": "1"}
	bodyJSON, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/admin/sync-mainstation-token", bytes.NewReader(bodyJSON))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+newToken)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("id", 1)
	c.Set("role", 10)

	h.SyncMainStationToken(c)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp syncTokenResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Synced {
		t.Errorf("expected synced=true, got %v", resp.Synced)
	}
	if resp.Reason != "updated" {
		t.Errorf("expected reason='updated', got '%s'", resp.Reason)
	}

	stored, err := h.secretMgr.Get(nil, "mainstation_admin_token")
	if err != nil || stored != newToken {
		t.Errorf("expected secret updated to '%s', got '%s' (err=%v)", newToken, stored, err)
	}

	snap := health.Get()
	if !snap.AdminTokenHealthy {
		t.Errorf("expected health=true after sync")
	}
	if snap.Source != health.SourceSynced {
		t.Errorf("expected source=%s, got %s", health.SourceSynced, snap.Source)
	}
}

// T4: sync 端点 — uid=1 + token 与 secret 已一致 → 200 {synced:false, reason:"already_in_sync"}
func TestSyncToken_AlreadyInSync(t *testing.T) {
	h := setupTest(t)

	sameToken := "stable-token-xxxxxxxx"
	h.secretMgr.Set(nil, "mainstation_admin_token", sameToken)

	body := map[string]string{"token": sameToken, "userId": "1"}
	bodyJSON, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/admin/sync-mainstation-token", bytes.NewReader(bodyJSON))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+sameToken)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("id", 1)
	c.Set("role", 10)

	h.SyncMainStationToken(c)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d", w.Code)
	}
	var resp syncTokenResp
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Synced {
		t.Errorf("expected synced=false (already in sync)")
	}
	if resp.Reason != "already_in_sync" {
		t.Errorf("expected reason='already_in_sync', got '%s'", resp.Reason)
	}
}

// T2: sync 端点 — body.token 与 header bearer 不一致 → 400 token_mismatch
func TestSyncToken_TokenMismatch(t *testing.T) {
	h := setupTest(t)

	body := map[string]string{"token": "body-token", "userId": "1"}
	bodyJSON, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/admin/sync-mainstation-token", bytes.NewReader(bodyJSON))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer header-token")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("id", 1)
	c.Set("role", 10)

	h.SyncMainStationToken(c)

	if w.Code != 400 {
		t.Errorf("expected 400, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != "token_mismatch" {
		t.Errorf("expected code='token_mismatch', got '%v'", resp["code"])
	}
}

// T8: health 端点 — health=true 但 cron 表 5 分钟内有 sqlexec 失败 → adminTokenHealthy=false
func TestHealth_CronSignalOverride(t *testing.T) {
	h := setupTest(t)

	failure := opsdb.CronRunHistory{
		JobId:     "probe_tick",
		Status:    "fail",
		ErrMsg:    "sqlexec: unknown code ",
		StartedAt: time.Now().Add(-2 * time.Minute).UTC(),
	}
	h.db.Create(&failure)

	health.MarkHealthy(health.SourceStartupProbe)

	req := httptest.NewRequest("GET", "/admin/health", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Health(c)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d", w.Code)
	}
	var resp struct {
		Success bool       `json:"success"`
		Data    healthResp `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.AdminTokenHealthy {
		t.Errorf("expected adminTokenHealthy=false due to cron signal")
	}
	if resp.Data.Source != health.SourceCronSignal {
		t.Errorf("expected source=%s, got %s", health.SourceCronSignal, resp.Data.Source)
	}
	if len(resp.Data.RecentCronFailures) == 0 {
		t.Errorf("expected recentCronFailures to have 1 entry")
	}
}

// T9: health 端点 — cron 表只有 6 分钟前的失败（窗外）→ adminTokenHealthy=true
func TestHealth_OutOfWindowFailure(t *testing.T) {
	h := setupTest(t)

	failure := opsdb.CronRunHistory{
		JobId:     "probe_tick",
		Status:    "fail",
		ErrMsg:    "sqlexec: unknown code",
		StartedAt: time.Now().Add(-6 * time.Minute).UTC(),
	}
	h.db.Create(&failure)

	health.MarkHealthy(health.SourceStartupProbe)

	req := httptest.NewRequest("GET", "/admin/health", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Health(c)

	var resp struct {
		Success bool       `json:"success"`
		Data    healthResp `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if !resp.Data.AdminTokenHealthy {
		t.Errorf("expected adminTokenHealthy=true (out-of-window failure should not affect)")
	}
	if len(resp.Data.RecentCronFailures) > 0 {
		t.Errorf("expected no recentCronFailures (out of 5min window)")
	}
}

// T9b: 反向恢复 — health 包是 unhealthy(cron_signal) 但 5min 窗口已无失败 → 自动恢复 healthy
func TestHealth_AutoRecoverFromCronSignal(t *testing.T) {
	h := setupTest(t)

	// 模拟之前 cron_signal 标记 unhealthy
	health.MarkUnhealthy("sqlexec: unknown code", health.SourceCronSignal)

	// 当前窗口内无 cron 失败（不插数据）

	req := httptest.NewRequest("GET", "/admin/health", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Health(c)

	var resp struct {
		Success bool       `json:"success"`
		Data    healthResp `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if !resp.Data.AdminTokenHealthy {
		t.Errorf("expected adminTokenHealthy=true after window expired (auto recover)")
	}

	// 同时 health 包内状态也应已恢复
	snap := health.Get()
	if !snap.AdminTokenHealthy {
		t.Errorf("expected health pkg state to be healthy after auto recover")
	}
}

// 反向恢复不应影响 startup_probe / runtime_401 来源（这些必须由其他路径显式刷新）
func TestHealth_NoAutoRecoverFromStartupProbe(t *testing.T) {
	h := setupTest(t)

	health.MarkUnhealthy("startup probe got 401", health.SourceStartupProbe)

	req := httptest.NewRequest("GET", "/admin/health", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Health(c)

	var resp struct {
		Success bool       `json:"success"`
		Data    healthResp `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if resp.Data.AdminTokenHealthy {
		t.Errorf("expected adminTokenHealthy=false (startup_probe should NOT auto-recover)")
	}
}
