package logaggr

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 把日志归集薄客户端挂到 /f/logaggr/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 logaggr feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "logaggr" }
func (f *Feature) Title() string { return "日志归集" }

// Mount 挂载 API + 内嵌 UI。pattern 相对于外壳注入的 /f/logaggr 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream)
	// 注入主站集合来源，启用 /api/trace 跨站上游追链。Stations 缺失时降级为仅当前站 request_id 检索。
	if deps.Stations != nil {
		f.h.WithMainStations(func() []StationInfo {
			mains := deps.Stations.MainStations()
			out := make([]StationInfo, 0, len(mains))
			for _, s := range mains {
				out = append(out, StationInfo{ID: s.ID, Name: s.Name})
			}
			return out
		})
	}
	r.Handle(http.MethodGet, "/api/query", f.h.Query)
	r.Handle(http.MethodGet, "/api/stat", f.h.Stat)
	r.Handle(http.MethodGet, "/api/currency", f.h.Currency)
	r.Handle(http.MethodGet, "/api/trace", f.h.Trace)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
