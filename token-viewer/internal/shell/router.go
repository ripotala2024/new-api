// Package shell 定义 token-viewer 的路由接口。
package shell

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"log/slog"
)

// Deps 注入横切能力。
type Deps struct {
	Stations *station.Registry
	Upstream func(stationID string) upstream.Upstream
	Notify   notify.DingTalk
	Logger   *slog.Logger
}

// Router 抽象路由接口。
type Router interface {
	Handle(method, pattern string, h http.HandlerFunc)
}

// PrefixRouter 实现带前缀的路由器。
type PrefixRouter struct {
	Mux    *http.ServeMux
	Prefix string
}

func (r *PrefixRouter) Handle(method, pattern string, h http.HandlerFunc) {
	fullPattern := method + " " + r.Prefix + pattern
	r.Mux.HandleFunc(fullPattern, h)
}
