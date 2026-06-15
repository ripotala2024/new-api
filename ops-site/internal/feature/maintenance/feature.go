package maintenance

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把数据维护薄客户端挂到 /f/maintenance/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 maintenance feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "maintenance" }
func (f *Feature) Title() string { return "数据维护" }

// Mount 挂载 API + 内嵌 UI。pattern 相对外壳注入的 /f/maintenance 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream, deps.Stations.Default().ID)
	r.Handle(http.MethodPost, "/api/purge-logs", f.h.PurgeLogs)
	r.Handle(http.MethodPost, "/api/purge-quota", f.h.PurgeQuota)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
