package modeltest

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把模型测试薄客户端挂到 /f/modeltest/。
// 零持久化：只取 deps.Logger，绝不取 LocalDB/Upstream/Stations。
type Feature struct {
	h *Handler
}

// NewFeature 构造 modeltest feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "modeltest" }
func (f *Feature) Title() string { return "模型测试" }

// Mount 挂载 API + 内嵌 UI。仅传 Logger 给 handler，杜绝持久化依赖。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Logger)
	r.Handle(http.MethodGet, "/api/catalog", f.h.Catalog)
	r.Handle(http.MethodGet, "/api/prompts", f.h.Prompts)
	r.Handle(http.MethodPost, "/api/run", f.h.Run)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 零持久化薄客户端：无后台任务、无本地表（绝不返回 Migrations）。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
