package channel

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把渠道管理薄客户端挂到 /f/channel/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 channel feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "channel" }
func (f *Feature) Title() string { return "渠道管理" }

// Mount 挂载 API + 内嵌 UI。pattern 相对于外壳注入的 /f/channel 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream)
	r.Handle(http.MethodGet, "/api/list", f.h.List)
	r.Handle(http.MethodPost, "/api/disable", f.h.Disable)
	r.Handle(http.MethodPost, "/api/enable", f.h.Enable)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
