// Package datasource 是「数据源设置」功能模块：统一管理运营站点、关联站点、上游三类数据源配置。
package datasource

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed ui/*
var uiFS embed.FS

// NS 是本地存储命名空间（与 datasourcestore.NS 对齐，供 serve.go 登记迁移）。
const NS = datasourcestore.NS

// Feature 实现 shell.Feature，提供运营站点/关联站点/上游三类数据源配置 CRUD + UI。
// Task 4/5/6 已装配运营/关联/上游三部分 handler；上游余额采集 job 与真正 QueryBalance provider 由 Task 7 追加。
type Feature struct{}

// NewFeature 构造 datasource feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "datasource" }
func (f *Feature) Title() string { return "数据源设置" }

// Mount 装配运营站点/关联站点/上游站点 CRUD/test/SQL 执行/导入 API 与内嵌 UI。库或密钥缺失时降级为只读空态。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var oh *operateHandler
	var lh *linkedHandler
	var uh *upstreamHandler
	db := deps.LocalDB(NS)
	secret := []byte(os.Getenv("OPS_SECRET_KEY"))
	if db != nil {
		store, err := datasourcestore.New(db, secret)
		if err != nil {
			if deps.Logger != nil {
				deps.Logger.Warn("datasource store init failed", "err", err)
			}
		} else {
			oh = newOperateHandler(store, deps.Stations, &http.Client{Timeout: 15 * time.Second})
			lh = newLinkedHandler(store)
			// queryFn 暂用占位实现（真正的 QueryBalance provider 由 Task 7 接入并覆盖 poll 注入）。
			uh = newUpstreamHandler(store, unimplementedQueryFn)
		}
	}
	if oh == nil || lh == nil || uh == nil {
		r.Handle(http.MethodGet, "/api/operate/stations", unavailable)
		r.Handle(http.MethodGet, "/api/linked/sites", unavailable)
		r.Handle(http.MethodGet, "/api/upstream/targets", unavailable)
		r.Handle(http.MethodGet, "/", f.serveUI)
		return
	}
	r.Handle(http.MethodGet, "/api/operate/stations", oh.List)
	r.Handle(http.MethodPost, "/api/operate/stations", oh.Upsert)
	r.Handle(http.MethodDelete, "/api/operate/stations", oh.Delete)
	r.Handle(http.MethodPost, "/api/operate/test", oh.Test)
	r.Handle(http.MethodGet, "/api/operate/sql-exec", oh.SqlExecStatus)
	r.Handle(http.MethodPost, "/api/operate/sql-exec", oh.SqlExecToggle)
	r.Handle(http.MethodPost, "/api/operate/sql-exec/whitelist", oh.SqlExecWhitelist)
	r.Handle(http.MethodGet, "/api/linked/sites", lh.List)
	r.Handle(http.MethodPost, "/api/linked/sites", lh.Create)
	r.Handle(http.MethodPut, "/api/linked/sites", lh.Update)
	r.Handle(http.MethodDelete, "/api/linked/sites", lh.Delete)
	r.Handle(http.MethodGet, "/api/upstream/targets", uh.List)
	r.Handle(http.MethodPost, "/api/upstream/targets", uh.Create)
	r.Handle(http.MethodPut, "/api/upstream/targets/{id}", uh.Update)
	r.Handle(http.MethodDelete, "/api/upstream/targets/{id}", uh.Delete)
	r.Handle(http.MethodGet, "/api/upstream/targets/{id}/trend", uh.Trend)
	r.Handle(http.MethodPost, "/api/upstream/test-connection", uh.TestConn)
	r.Handle(http.MethodGet, "/api/upstream/import/template", uh.ImportTemplate)
	r.Handle(http.MethodPost, "/api/upstream/import/preview", uh.ImportPreview)
	r.Handle(http.MethodPost, "/api/upstream/import/commit", uh.ImportCommit)
	r.Handle(http.MethodGet, "/", f.serveUI)
}

// unimplementedQueryFn 是 Task 7 落地前的占位查询函数，恒返回错误（TestConn 会得到 ok:false）。
// Task 7 完成后 feature.go 应改用真正的 QueryBalance 并调用 uh.withPoll 注入 PollJob。
func unimplementedQueryFn(_ context.Context, _ string, _ string, _ int64) (float64, error) {
	return 0, errors.New("上游余额查询未接入（Task 7 待完成）")
}

// serveUI 返回内嵌 UI 首页；UI 页面由 Task 9 建立，此前 ui/ 下放最小占位页避免 embed 失败。
func (f *Feature) serveUI(w http.ResponseWriter, _ *http.Request) {
	b, _ := uiFS.ReadFile("ui/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

// unavailable 在存储不可用（无 OPS_SECRET_KEY 等）时回 503。
func unavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "datasource store unavailable (check OPS_SECRET_KEY)", http.StatusServiceUnavailable)
}

func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return datasourcestore.Migrations() }
