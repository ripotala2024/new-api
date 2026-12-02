package billingalert

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type Feature struct{ jobs []jobs.Job }

func NewFeature() *Feature            { return &Feature{} }
func (*Feature) ID() string           { return NS }
func (*Feature) Title() string        { return "扣费异常预警" }
func (*Feature) Migrations() []string { return Migrations() }
func (f *Feature) Jobs() []jobs.Job   { return f.jobs }

// Mount 挂载扣费异常 API 与轮询任务；页面已迁移为 SPA 原生页（web/src/features/billingalert），
// 旧地址与钉钉告警链接（/f/billingalert/?station=<id>）统一重定向到外壳。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)

	var api featureRuntime
	api.deps = deps
	api.baseURL = strings.TrimRight(os.Getenv("OPS_SITE_BASE_URL"), "/")
	if deps.LocalDB != nil {
		api.db = deps.LocalDB(NS)
	}
	if api.db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("billingalert: local db unavailable, feature degraded")
		}
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusServiceUnavailable, "预警数据库不可用")
		}
		r.Handle(http.MethodGet, "/api/", unavailable)
		r.Handle(http.MethodPut, "/api/", unavailable)
		r.Handle(http.MethodPost, "/api/", unavailable)
		return
	}
	if deps.Stations != nil && deps.Upstream != nil {
		f.jobs = []jobs.Job{{Name: NS + ".poll", Interval: time.Minute, Run: api.run}}
	}
	r.Handle(http.MethodGet, "/api/stations", api.stations)
	r.Handle(http.MethodGet, "/api/records", api.records)
	r.Handle(http.MethodGet, "/api/notification-config", api.getNotificationConfig)
	r.Handle(http.MethodPut, "/api/notification-config", api.updateNotificationConfig)
	r.Handle(http.MethodPost, "/api/records/{id}/resolve", api.resolve)
}
