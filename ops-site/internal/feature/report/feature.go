package report

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把 BI 报表薄客户端挂到 /f/report/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 report feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "report" }
func (f *Feature) Title() string { return "BI 报表" }

// Mount 挂载 API + 内嵌 UI。pattern 相对外壳注入的 /f/report 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream, deps.Stations.Default().ID)
	r.Handle(http.MethodGet, "/api/consume-top-n", f.h.ConsumeTopN)
	r.Handle(http.MethodGet, "/api/by-model", f.h.ByModel)
	r.Handle(http.MethodGet, "/api/by-dept", f.h.ByDept)
	r.Handle(http.MethodGet, "/api/token-dist", f.h.TokenDist)
	r.Handle(http.MethodGet, "/api/errors", f.h.ErrorLogs)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
