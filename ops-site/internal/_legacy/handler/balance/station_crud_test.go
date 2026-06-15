package balance

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

// fakeSecrets 内存版 secret.Manager
type fakeSecrets struct {
	m map[string]string
}

func newFakeSecrets() *fakeSecrets { return &fakeSecrets{m: map[string]string{}} }

func (f *fakeSecrets) Set(_ context.Context, name, plaintext string) error {
	f.m[name] = plaintext
	return nil
}
func (f *fakeSecrets) Get(_ context.Context, name string) (string, error) {
	v, ok := f.m[name]
	if !ok {
		return "", fmt.Errorf("not found")
	}
	return v, nil
}
func (f *fakeSecrets) Delete(_ context.Context, name string) error {
	delete(f.m, name)
	return nil
}
func (f *fakeSecrets) List(_ context.Context) ([]string, error) { return nil, nil }

// fakePoller 返回固定快照
type fakePoller struct {
	db *gorm.DB
}

func (f *fakePoller) PollOne(stationID int64) (*opsdb.BalanceHistory, error) {
	var st opsdb.UpstreamStation
	if err := f.db.Where("id = ?", stationID).First(&st).Error; err != nil {
		return nil, err
	}
	return &opsdb.BalanceHistory{
		StationID: stationID,
		Ts:        time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC),
		Balance:   sql.NullFloat64{Float64: 88.5, Valid: true},
		Status:    sql.NullString{String: "sufficient", Valid: true},
		Source:    "manual",
	}, nil
}

func setup(t *testing.T) (*gin.Engine, *gorm.DB, *fakeSecrets) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.UpstreamStation{}, &opsdb.BalanceThreshold{}, &opsdb.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	audit.Init(db)

	secrets := newFakeSecrets()
	h := NewHandler(db, secrets, urlvalidator.ModeDev, &fakePoller{db: db})

	r := gin.New()
	r.GET("/balance/stations", h.ListUpstreamStations)
	r.POST("/balance/stations", h.CreateStation)
	r.PUT("/balance/stations/:id", h.UpdateStation)
	r.DELETE("/balance/stations/:id", h.DeleteStation)
	r.POST("/balance/stations/:id/poll", h.PollStationNow)
	r.PUT("/balance/threshold/:id", h.UpdateBalanceThreshold)
	return r, db, secrets
}

func doJSON(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func createOK(t *testing.T, r *gin.Engine) int64 {
	t.Helper()
	w := doJSON(t, r, http.MethodPost, "/balance/stations", map[string]any{
		"name":     "华东节点",
		"type":     "new-api",
		"base_url": "http://192.168.1.10:3000",
		"token":    "sk-test-token",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Data.ID
}

func TestCreateStation_PersistsSecretRefAndAudit(t *testing.T) {
	r, db, secrets := setup(t)
	id := createOK(t, r)

	var st opsdb.UpstreamStation
	if err := db.First(&st, id).Error; err != nil {
		t.Fatal(err)
	}
	wantRef := fmt.Sprintf("upstream_station_token_%d", id)
	if st.UserTokenRef != wantRef {
		t.Fatalf("user_token_ref: want %s, got %s", wantRef, st.UserTokenRef)
	}
	if secrets.m[wantRef] != "sk-test-token" {
		t.Fatalf("secret not stored: %+v", secrets.m)
	}
	if !st.Enabled {
		t.Fatal("enabled should default to true")
	}

	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "upstream_station.create").Count(&n)
	if n != 1 {
		t.Fatalf("audit rows: want 1, got %d", n)
	}
}

func TestCreateStation_DuplicateName409(t *testing.T) {
	r, _, _ := setup(t)
	createOK(t, r)
	w := doJSON(t, r, http.MethodPost, "/balance/stations", map[string]any{
		"name":     "华东节点",
		"type":     "custom",
		"base_url": "http://192.168.1.11:3000",
		"token":    "tk",
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("status: want 409, got %d", w.Code)
	}
}

func TestCreateStation_InvalidTypeAndURL400(t *testing.T) {
	r, _, _ := setup(t)
	w := doJSON(t, r, http.MethodPost, "/balance/stations", map[string]any{
		"name": "x", "type": "bogus", "base_url": "http://192.168.1.10", "token": "tk",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad type: want 400, got %d", w.Code)
	}
	w = doJSON(t, r, http.MethodPost, "/balance/stations", map[string]any{
		"name": "y", "type": "custom", "base_url": "ftp://192.168.1.10", "token": "tk",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad url: want 400, got %d", w.Code)
	}
}

func TestUpdateStation_RotateTokenAndRename(t *testing.T) {
	r, db, secrets := setup(t)
	id := createOK(t, r)

	w := doJSON(t, r, http.MethodPut, fmt.Sprintf("/balance/stations/%d", id), map[string]any{
		"name":    "华东-2",
		"token":   "sk-rotated",
		"enabled": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}

	var st opsdb.UpstreamStation
	_ = db.First(&st, id).Error
	if st.Name != "华东-2" || st.Enabled {
		t.Fatalf("updated row: %+v", st)
	}
	if secrets.m[st.UserTokenRef] != "sk-rotated" {
		t.Fatalf("token not rotated: %+v", secrets.m)
	}

	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "upstream_station.update").Count(&n)
	if n != 1 {
		t.Fatalf("audit rows: want 1, got %d", n)
	}
}

func TestDeleteStation_RemovesThresholdAndSecret(t *testing.T) {
	r, db, secrets := setup(t)
	id := createOK(t, r)
	// 配一条阈值，删除站点时应级联清掉
	if w := doJSON(t, r, http.MethodPut, fmt.Sprintf("/balance/threshold/%d", id), map[string]any{
		"sufficient_min": 100.0, "warning_min": 50.0,
	}); w.Code != http.StatusOK {
		t.Fatalf("threshold status=%d body=%s", w.Code, w.Body.String())
	}

	w := doJSON(t, r, http.MethodDelete, fmt.Sprintf("/balance/stations/%d", id), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}

	var n int64
	db.Model(&opsdb.UpstreamStation{}).Count(&n)
	if n != 0 {
		t.Fatal("station should be deleted")
	}
	db.Model(&opsdb.BalanceThreshold{}).Count(&n)
	if n != 0 {
		t.Fatal("threshold should be deleted")
	}
	if len(secrets.m) != 0 {
		t.Fatalf("secret should be cleaned: %+v", secrets.m)
	}
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "upstream_station.delete").Count(&n)
	if n != 1 {
		t.Fatalf("audit rows: want 1, got %d", n)
	}
}

func TestPollStationNow(t *testing.T) {
	r, _, _ := setup(t)
	id := createOK(t, r)

	w := doJSON(t, r, http.MethodPost, fmt.Sprintf("/balance/stations/%d/poll", id), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("poll status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Balance *float64 `json:"balance"`
			Status  *string  `json:"status"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.Balance == nil || *resp.Data.Balance != 88.5 || resp.Data.Status == nil || *resp.Data.Status != "sufficient" {
		t.Fatalf("poll resp: %s", w.Body.String())
	}

	if w := doJSON(t, r, http.MethodPost, "/balance/stations/9999/poll", nil); w.Code != http.StatusNotFound {
		t.Fatalf("poll missing: want 404, got %d", w.Code)
	}
}

func TestUpdateThreshold_WritesAudit(t *testing.T) {
	r, db, _ := setup(t)
	id := createOK(t, r)

	w := doJSON(t, r, http.MethodPut, fmt.Sprintf("/balance/threshold/%d", id), map[string]any{
		"sufficient_min": 100.0, "warning_min": 50.0,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("threshold status=%d body=%s", w.Code, w.Body.String())
	}
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "balance_threshold.update").Count(&n)
	if n != 1 {
		t.Fatalf("audit rows: want 1, got %d", n)
	}
}
