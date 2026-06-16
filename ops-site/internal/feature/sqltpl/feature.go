package sqltpl

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把 SQL 模板管理薄客户端挂到 /f/sqltpl/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 sqltpl feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "sqltpl" }
func (f *Feature) Title() string { return "SQL 模板" }

// Mount 挂载 API + 内嵌 UI。pattern 相对外壳注入的 /f/sqltpl 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Stations, deps.Upstream)
	r.Handle(http.MethodGet, "/api/list", f.h.List)
	r.Handle(http.MethodGet, "/api/get", f.h.Get)
	r.Handle(http.MethodPost, "/api/create", f.h.Create)
	r.Handle(http.MethodPut, "/api/update", f.h.Update)
	r.Handle(http.MethodDelete, "/api/delete", f.h.Delete)
	r.Handle(http.MethodPatch, "/api/toggle", f.h.Toggle)
	r.Handle(http.MethodPost, "/api/query", f.h.Query)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
