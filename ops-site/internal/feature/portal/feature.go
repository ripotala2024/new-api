package portal

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，关联系统站点导航入口（iframe）。
// 站点 CRUD 落本地 SQLite（明文存储，无凭据），命名空间见 NS。
type Feature struct {
	h *handler
}

// NewFeature 构造 portal feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "portal" }
func (f *Feature) Title() string { return "关联系统" }

// Mount 取本地库挂载 CRUD API + UI；库不可用时降级为只读 UI（无 CRUD 路由）。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Warn("portal local db unavailable")
		}
		r.Handle(http.MethodGet, "/view", f.serveView)
		r.Handle(http.MethodGet, "/", f.serveUI)
		return
	}
	f.h = newHandler(&portalStore{db: db})
	r.Handle(http.MethodGet, "/api/sites", f.h.List)
	r.Handle(http.MethodPost, "/api/sites", f.h.Create)
	r.Handle(http.MethodPut, "/api/sites", f.h.Update)
	r.Handle(http.MethodDelete, "/api/sites", f.h.Delete)
	r.Handle(http.MethodGet, "/view", f.serveView)
	r.Handle(http.MethodGet, "/", f.serveUI)
}

func (f *Feature) serveUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

// serveView 输出 iframe 承载页；不依赖 DB（url 由页面内 fetch /api/sites 定位）。
func (f *Feature) serveView(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(viewHTML)
}

func (f *Feature) Jobs() []jobs.Job     { return nil } // 无 SK 无后台 job
func (f *Feature) Migrations() []string { return Migrations() }
