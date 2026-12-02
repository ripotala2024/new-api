package modeltest

import (
	"database/sql"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把模型测试挂到 /f/modeltest/。
// 铁律8：Run/Catalog/Prompts 仍零持久化（h 只持 Logger）；
// 只有模板 CRUD（t）持有 store —— 模板表绝无 url/sk/token 凭证列。
type Feature struct {
	h *Handler
	t *templateHandler
}

// NewFeature 构造 modeltest feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "modeltest" }
func (f *Feature) Title() string { return "模型测试" }

// Mount 挂载 API，并将旧页面入口重定向到 SPA 外壳。
// 页面已迁移为 SPA 原生页（web/src/features/modeltest）；Run handler 仍零持久化。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var db *sql.DB
	if deps.LocalDB != nil {
		db = deps.LocalDB(NS)
	}
	f.h = New(deps.Logger) // Run/Catalog/Prompts 仍零持久化
	f.t = newTemplateHandler(db)

	r.Handle(http.MethodGet, "/api/catalog", f.h.Catalog)
	r.Handle(http.MethodGet, "/api/prompts", f.h.Prompts)
	r.Handle(http.MethodPost, "/api/run", f.h.Run)
	r.Handle(http.MethodGet, "/api/templates", f.t.List)
	r.Handle(http.MethodPost, "/api/templates", f.t.Create)
	r.Handle(http.MethodPut, "/api/templates", f.t.Update)
	r.Handle(http.MethodDelete, "/api/templates", f.t.Delete)
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)
}

// 无后台任务。Migrations 仅建模板表（无凭证列）。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return Migrations() }
