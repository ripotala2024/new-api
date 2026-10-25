// Package mhome 是移动端首页：窄屏下的功能入口网格。
//
// 它消费外壳已有的 GET /api/nav（已按 group.go 分组聚合、已过权限过滤），
// 不自持数据、不自建鉴权，故无本地库也无周期任务。
// 该 feature 被 server/group.go 的 navExcluded 排除出 PC 侧栏——它是移动端入口，
// 出现在桌面导航里只是一项无意义的跳转。
package mhome

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 移动端首页，无状态。
type Feature struct{}

// NewFeature 构造 mhome feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "mhome" }
func (f *Feature) Title() string        { return "移动端首页" }
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }

// Mount 挂内嵌 UI：/ 是入口网格，/monitor 是「监控」tab 的外站聚合页。
// 两页的数据都来自外壳既有接口（/api/nav、/f/datasource/api/linked/sites），本包无自有 API。
func (f *Feature) Mount(r shell.Router, _ shell.Deps) {
	r.Handle(http.MethodGet, "/", servePage(indexHTML))
	r.Handle(http.MethodGet, "/monitor", servePage(monitorHTML))
}

func servePage(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(body)
	}
}
