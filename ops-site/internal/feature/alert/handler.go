package alert

import (
	"encoding/json"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// Handler alert 测试发送页：预览各类告警 markdown + 经钉钉 webhook 发测试消息。
type Handler struct {
	notify notify.DingTalk
}

// NewHandler 构造 handler。notify 为 nil 时发送降级为不可用。
func NewHandler(n notify.DingTalk) *Handler { return &Handler{notify: n} }

type previewReq struct {
	Kind string `json:"kind"` // balance | degrade | custom
	// balance
	Target    string  `json:"target"`
	Balance   float64 `json:"balance"`
	Threshold float64 `json:"threshold"`
	// degrade
	RuleName  string `json:"rule_name"`
	ChannelID int64  `json:"channel_id"`
	Action    string `json:"action"`
	Actual    int    `json:"actual"`
	// custom
	Markdown string `json:"markdown"`
}

// render 把请求渲染成最终 markdown。
func (req previewReq) render() string {
	switch req.Kind {
	case "balance":
		return BalanceMarkdown(req.Target, req.Balance, req.Threshold)
	case "degrade":
		return DegradeMarkdown(req.RuleName, req.ChannelID, req.Action, req.Actual)
	default:
		return req.Markdown
	}
}

// Preview POST /f/alert/api/preview → 返回渲染后的 markdown（不发送）。
func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) {
	var req previewReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"markdown": req.render()})
}

// Send POST /f/alert/api/send → 渲染并经钉钉 webhook 实际发送。
func (h *Handler) Send(w http.ResponseWriter, r *http.Request) {
	var req previewReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	md := req.render()
	if md == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "消息内容为空", "code": "empty_markdown"})
		return
	}
	if err := h.notify.Send(r.Context(), md); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "send_failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "markdown": md})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg, "code": "alert_error"})
}
