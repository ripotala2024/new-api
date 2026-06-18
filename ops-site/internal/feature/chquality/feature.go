package chquality

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 渠道质量中心：聚合错误率品质 + 钻取错误日志。
// 无自有库/job，复用 dashboard(channel_daily/5min) + logdegrade(degrade_event)。
type Feature struct{}

// NewFeature 构造 chquality feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "chquality" }
func (f *Feature) Title() string        { return "渠道质量中心" }
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }

// Mount 挂 API + 内嵌 UI。handler 内按需取 dashboard/logdegrade 库 + upstream。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	h := NewHandler(deps)
	r.Handle(http.MethodGet, "/api/rank", h.Rank)
	r.Handle(http.MethodGet, "/api/kpi", h.KPI)
	r.Handle(http.MethodGet, "/api/channel/{id}/logs", h.ChannelLogs)
	r.Handle(http.MethodGet, "/api/channel/{id}/trend", h.ChannelTrend)
	r.Handle(http.MethodGet, "/api/channel/{id}/events", h.ChannelEvents)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}
