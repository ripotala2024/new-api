package chquality

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

// Handler 渠道质量中心 HTTP 处理器（Task 2.3/2.4 填实现）。
type Handler struct {
	deps shell.Deps
}

// NewHandler 由 Mount 注入 Deps，按需取 dashboard/logdegrade 库与上游。
func NewHandler(deps shell.Deps) *Handler { return &Handler{deps: deps} }

func (h *Handler) Rank(w http.ResponseWriter, _ *http.Request)          { notImplemented(w) }
func (h *Handler) KPI(w http.ResponseWriter, _ *http.Request)           { notImplemented(w) }
func (h *Handler) ChannelLogs(w http.ResponseWriter, _ *http.Request)   { notImplemented(w) }
func (h *Handler) ChannelTrend(w http.ResponseWriter, _ *http.Request)  { notImplemented(w) }
func (h *Handler) ChannelEvents(w http.ResponseWriter, _ *http.Request) { notImplemented(w) }

func notImplemented(w http.ResponseWriter) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
