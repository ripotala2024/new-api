package portal

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，号池/站点导航入口（iframe）。
// 无 SK、无本地库、无后台 job。
type Feature struct {
	sites []Site
}

// NewFeature 构造 portal feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "portal" }
func (f *Feature) Title() string { return "关联系统" }

// Mount 加载站点配置并挂载 API + UI。配置缺失则降级为空列表。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	path := os.Getenv("OPS_PORTAL_CONFIG")
	if path == "" {
		path = filepath.Join(".", "portal.yaml")
	}
	sites, err := loadPortalConfig(path)
	if err != nil && deps.Logger != nil {
		deps.Logger.Warn("portal config load failed", "err", err)
	}
	f.sites = sites

	r.Handle(http.MethodGet, "/api/sites", f.sitesHandler)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

func (f *Feature) Jobs() []jobs.Job     { return nil } // 无 SK 无库无 job
func (f *Feature) Migrations() []string { return nil }
