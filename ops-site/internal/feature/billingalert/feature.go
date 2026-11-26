package billingalert

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed ui/*
var assets embed.FS

type Feature struct{ jobs []jobs.Job }

func NewFeature() *Feature            { return &Feature{} }
func (*Feature) ID() string           { return NS }
func (*Feature) Title() string        { return "扣费异常预警" }
func (*Feature) Migrations() []string { return Migrations() }
func (f *Feature) Jobs() []jobs.Job   { return f.jobs }

func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var api featureRuntime
	api.deps = deps
	api.baseURL = strings.TrimRight(os.Getenv("OPS_SITE_BASE_URL"), "/")
	if deps.LocalDB != nil {
		api.db = deps.LocalDB(NS)
	}
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, r *http.Request) {
		if api.db == nil {
			http.Error(w, "预警数据库不可用", http.StatusServiceUnavailable)
			return
		}
		http.ServeFileFS(w, r, assets, "ui/index.html")
	})
	if api.db == nil {
		return
	}
	if deps.Stations != nil && deps.Upstream != nil {
		f.jobs = []jobs.Job{{Name: NS + ".poll", Interval: time.Minute, Run: api.run}}
	}
	ui, _ := fs.Sub(assets, "ui")
	r.Handle(http.MethodGet, "/ui/", http.StripPrefix("/f/"+NS+"/ui/", http.FileServer(http.FS(ui))).ServeHTTP)
	r.Handle(http.MethodGet, "/api/stations", api.stations)
	r.Handle(http.MethodGet, "/api/records", api.records)
	r.Handle(http.MethodGet, "/api/notification-config", api.getNotificationConfig)
	r.Handle(http.MethodPut, "/api/notification-config", api.updateNotificationConfig)
	r.Handle(http.MethodPost, "/api/records/{id}/resolve", api.resolve)
}
