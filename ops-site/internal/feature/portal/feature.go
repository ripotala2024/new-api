package portal

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，关联系统站点导航入口（iframe）。
// 站点 CRUD 直接读写 portal.yaml 配置文件，无 SK、无本地库、无后台 job。
type Feature struct {
	h *handler
}

// NewFeature 构造 portal feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "portal" }
func (f *Feature) Title() string { return "关联系统" }

// Mount 从 portal.yaml 载入站点列表，挂载 CRUD API + UI。
// 增删改在内存列表上进行并整体写回配置文件（全量保存）。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	path := os.Getenv("OPS_PORTAL_CONFIG")
	if path == "" {
		path = filepath.Join(".", "portal.yaml")
	}
	sites, err := loadPortalConfig(path)
	if err != nil && deps.Logger != nil {
		deps.Logger.Warn("portal config load failed", "err", err)
	}
	assignMissingIDs(sites)
	f.h = newHandler(path, sites)

	r.Handle(http.MethodGet, "/api/sites", f.h.List)
	r.Handle(http.MethodPost, "/api/sites", f.h.Create)
	r.Handle(http.MethodPut, "/api/sites", f.h.Update)
	r.Handle(http.MethodDelete, "/api/sites", f.h.Delete)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

func (f *Feature) Jobs() []jobs.Job     { return nil } // 无 SK 无库无 job
func (f *Feature) Migrations() []string { return nil } // 配置文件存储，无本地表

// assignMissingIDs 给配置文件中缺 id（id==0）的旧条目补分配唯一 id，
// 兼容历史 portal.yaml（只有 name/url、无 id）。原地修改切片。
func assignMissingIDs(sites []SiteRow) {
	var max int64
	for _, s := range sites {
		if s.ID > max {
			max = s.ID
		}
	}
	for i := range sites {
		if sites[i].ID == 0 {
			max++
			sites[i].ID = max
		}
	}
}
