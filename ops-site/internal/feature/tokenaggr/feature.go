package tokenaggr

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 把令牌归集薄客户端挂到 /f/tokenaggr/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 tokenaggr feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "tokenaggr" }
func (f *Feature) Title() string { return "令牌归集" }

// Mount 挂载 API + 内嵌 UI。pattern 相对于外壳注入的 /f/tokenaggr 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream, deps.Audit)
	r.Handle(http.MethodGet, "/api/query", f.h.Query)
	r.Handle(http.MethodGet, "/api/export", f.h.Export)
	r.Handle(http.MethodGet, "/api/currency", f.h.Currency)
	r.Handle(http.MethodPost, "/api/quota-delta", f.h.QuotaDelta)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
