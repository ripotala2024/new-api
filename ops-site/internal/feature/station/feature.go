// Package station 是「数据源站点」功能模块：管理带管理员令牌的上游主站配置。
package station

import (
	"embed"
	"net/http"
	"os"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
)

//go:embed ui/*
var uiFS embed.FS

// NS 是本地存储命名空间（与 stationstore.NS 对齐，供 serve.go 登记迁移）。
const NS = stationstore.NS

// Feature 实现 shell.Feature，提供数据源站点 CRUD + 连通测试 + UI。
type Feature struct{}

// NewFeature 构造 station feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "station" }
func (f *Feature) Title() string { return "数据源站点" }

// Mount 装配 CRUD/test API 与内嵌 UI。库或密钥缺失时降级为只读空态。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var h *handler
	db := deps.LocalDB(NS)
	secret := []byte(os.Getenv("OPS_SECRET_KEY"))
	if db != nil {
		store, err := stationstore.New(db, secret)
		if err != nil {
			if deps.Logger != nil {
				deps.Logger.Warn("station store init failed", "err", err)
			}
		} else {
			h = newHandler(store, deps.Stations, &http.Client{Timeout: 15 * time.Second})
		}
	}
	if h == nil {
		r.Handle(http.MethodGet, "/api/stations", unavailable)
		r.Handle(http.MethodGet, "/", f.serveUI)
		return
	}
	r.Handle(http.MethodGet, "/api/stations", h.List)
	r.Handle(http.MethodPost, "/api/stations", h.Upsert)
	r.Handle(http.MethodDelete, "/api/stations", h.Delete)
	r.Handle(http.MethodPost, "/api/test", h.Test)
	r.Handle(http.MethodGet, "/api/sql-exec", h.SqlExecStatus)
	r.Handle(http.MethodPost, "/api/sql-exec", h.SqlExecToggle)
	r.Handle(http.MethodPost, "/api/sql-exec/whitelist", h.SqlExecWhitelist)
	r.Handle(http.MethodGet, "/", f.serveUI)
}

func (f *Feature) serveUI(w http.ResponseWriter, _ *http.Request) {
	b, _ := uiFS.ReadFile("ui/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

// unavailable 在存储不可用（无 OPS_SECRET_KEY 等）时回 503。
func unavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "station store unavailable (check OPS_SECRET_KEY)", http.StatusServiceUnavailable)
}

func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return stationstore.Migrations() }
