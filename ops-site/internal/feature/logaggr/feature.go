package logaggr

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Feature 保留错误详情所需的 trace API；日志查询主入口已迁移到分析站。
type Feature struct {
	h *Handler
}

// NewFeature 构造 logaggr feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "logaggr" }
func (f *Feature) Title() string { return "日志归集" }

// Mount 挂载 trace 等内部 API。pattern 相对于外壳注入的 /f/logaggr 前缀；旧页面根入口已下线。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream).WithTraceUpstream(newTraceUpstream(deps.Stations, deps.Upstream, &http.Client{Timeout: 60 * time.Second}))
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
	// 旧日志归集页面暂时下线，但 trace API 仍供错误监控详情抽屉使用。
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }

// newTraceUpstream 按实时站点配置选择链路日志来源。
// 已配置分析站时绝不回退源站；仅复用站点管理员 SK/UID，嵌入签名密钥不参与鉴权。
func newTraceUpstream(reg *station.Registry, source func(string) upstream.Upstream, client *http.Client) func(string) upstream.Upstream {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	// 单独复制客户端，禁止任何重定向（包括同域），避免认证头泄露或绕回源站。
	safeClient := *client
	safeClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return func(id string) upstream.Upstream {
		if reg != nil {
			if st, ok := reg.Get(id); ok && st.HasAnalytics() {
				origin, _ := station.NormalizeAnalyticsOrigin(st.AnalyticsURL)
				return upstream.NewClient(st.ID, origin.String(), st.SK, st.UID, &safeClient)
			}
		}
		if source == nil {
			return nil
		}
		return source(id)
	}
}
