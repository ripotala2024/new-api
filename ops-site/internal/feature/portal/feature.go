package portal

import (
	"context"
	"net/http"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，号池/站点导航入口（iframe）。
// 有本地库（站点 CRUD），无 SK、无后台 job。
type Feature struct {
	h *handler
}

// NewFeature 构造 portal feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "portal" }
func (f *Feature) Title() string { return "关联系统" }

// Mount 装配站点 store（首次以 yaml seed），挂载 CRUD API + UI。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	// yaml 作为首次 seed 来源。
	path := os.Getenv("OPS_PORTAL_CONFIG")
	if path == "" {
		path = filepath.Join(".", "portal.yaml")
	}
	seed, err := loadPortalConfig(path)
	if err != nil && deps.Logger != nil {
		deps.Logger.Warn("portal config load failed", "err", err)
	}
	db := deps.LocalDB(NS)
	f.h = newHandler(db)
	if db != nil {
		_ = f.h.store.SeedFromYAML(context.Background(), seed)
	}

	r.Handle(http.MethodGet, "/api/sites", f.h.List)
	r.Handle(http.MethodPost, "/api/sites", f.h.Create)
	r.Handle(http.MethodPut, "/api/sites", f.h.Update)
	r.Handle(http.MethodDelete, "/api/sites", f.h.Delete)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

func (f *Feature) Jobs() []jobs.Job     { return nil } // 无 SK 无 job
func (f *Feature) Migrations() []string { return Migrations() }
