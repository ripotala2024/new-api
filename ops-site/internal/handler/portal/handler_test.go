package portalhandler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

func setup(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.PortalLink{}, &opsdb.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	// audit.Write 使用全局 db，测试中必须注入
	audit.Init(db)
	r := gin.New()
	h := New(db, urlvalidator.ModeDev)
	r.GET("/api/v1/portal-links", h.List)
	r.POST("/api/v1/portal-links", h.Create)
	r.PUT("/api/v1/portal-links/:id", h.Update)
	r.DELETE("/api/v1/portal-links/:id", h.Delete)
	return r, db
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

func TestList_Grouped_DefaultFiltersDisabled(t *testing.T) {
	r, db := setup(t)
	db.Create(&opsdb.PortalLink{Name: "A", URL: "https://a.test", Category: "tools", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab"})
	disabled := &opsdb.PortalLink{Name: "B", URL: "https://b.test", Category: "tools", DisplayOrder: 1, Enabled: false, OpenMode: "new_tab"}
	db.Create(disabled)
	db.Model(&opsdb.PortalLink{}).Where("id = ?", disabled.Id).Update("enabled", false)

	w := doJSON(t, r, http.MethodGet, "/api/v1/portal-links", nil)
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Categories []struct {
				Name  string `json:"name"`
				Links []struct{ Name string } `json:"links"`
			} `json:"categories"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.Success || len(resp.Data.Categories) != 1 || len(resp.Data.Categories[0].Links) != 1 {
		t.Fatalf("disabled link should be filtered: %+v", resp)
	}
}

func TestList_IncludeDisabled_ReturnsFlatArray(t *testing.T) {
	r, db := setup(t)
	db.Create(&opsdb.PortalLink{Name: "A", URL: "https://a.test", Category: "x", Enabled: true, OpenMode: "new_tab"})
	disabled := &opsdb.PortalLink{Name: "B", URL: "https://b.test", Category: "x", Enabled: false, OpenMode: "new_tab"}
	db.Create(disabled)
	db.Model(&opsdb.PortalLink{}).Where("id = ?", disabled.Id).Update("enabled", false)

	w := doJSON(t, r, http.MethodGet, "/api/v1/portal-links?include_disabled=1", nil)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []opsdb.PortalLink `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Data.Items) != 2 {
		t.Fatalf("want 2 items, got %d", len(resp.Data.Items))
	}
}

func TestCreate_RejectsBadURL(t *testing.T) {
	r, _ := setup(t)
	w := doJSON(t, r, http.MethodPost, "/api/v1/portal-links",
		map[string]any{"name": "X", "url": "ftp://x", "category": "x"})
	if w.Code != 400 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
}

func TestCreate_WritesAuditLog(t *testing.T) {
	r, db := setup(t)
	w := doJSON(t, r, http.MethodPost, "/api/v1/portal-links",
		map[string]any{"name": "X", "url": "https://x.test", "category": "x"})
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "portal_link.create").Count(&n)
	if n != 1 {
		t.Fatalf("expect 1 audit log row for portal_link.create, got %d", n)
	}
}

func TestDelete_SoftDeletes_AndAudits(t *testing.T) {
	r, db := setup(t)
	pl := &opsdb.PortalLink{Name: "X", URL: "https://x.test", Category: "x", Enabled: true, OpenMode: "new_tab"}
	db.Create(pl)
	w := doJSON(t, r, http.MethodDelete, "/api/v1/portal-links/"+strconv.FormatInt(pl.Id, 10), nil)
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var got opsdb.PortalLink
	db.First(&got, pl.Id)
	if got.Enabled {
		t.Fatal("delete must soft-delete (enabled=false)")
	}
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "portal_link.delete").Count(&n)
	if n != 1 {
		t.Fatalf("expect 1 audit log row for portal_link.delete, got %d", n)
	}
}
