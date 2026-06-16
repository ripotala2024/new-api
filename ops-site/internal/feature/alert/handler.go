package alert

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// envWebhookKey 是默认钉钉 webhook 的环境变量名。
const envWebhookKey = "OPS_DINGTALK_WEBHOOK"

// Handler alert 测试发送页：预览各类告警 markdown + 经钉钉 webhook 发测试消息。
type Handler struct {
	notify notify.DingTalk
	// senderFor 按 url 造临时 sender；override webhook 仅本次请求生效，绝不持久化、不替换 h.notify。
	senderFor func(url string) notify.DingTalk
}

// NewHandler 构造 handler。notify 为 nil 时发送降级为不可用。
func NewHandler(n notify.DingTalk) *Handler {
	return &Handler{
		notify: n,
		senderFor: func(url string) notify.DingTalk {
			return notify.NewWebhook(url, &http.Client{Timeout: 10 * time.Second})
		},
	}
}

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
	// webhook override：仅本次请求临时生效，不持久化、不替换默认 sender。
	Webhook string `json:"webhook"`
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
	// override webhook 仅本次生效：经临时 sender 发送，绝不替换默认 h.notify。
	sender := h.notify
	if wh := strings.TrimSpace(req.Webhook); wh != "" {
		sender = h.senderFor(wh)
	}
	if err := sender.Send(r.Context(), md); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "send_failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "markdown": md})
}

// WebhookHint GET /f/alert/api/webhook-hint → 返回 env 默认 webhook 的打码串（供 UI placeholder）。
func (h *Handler) WebhookHint(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"hint": maskWebhook(os.Getenv(envWebhookKey))})
}

// maskWebhook 打码 webhook：保留协议+host+路径，access_token 仅留尾 4 位。
// 空串返回空串；token 不足 4 位仅返回掩码。
func maskWebhook(raw string) string {
	if raw == "" {
		return ""
	}
	const key = "access_token="
	i := strings.Index(raw, key)
	if i < 0 {
		return raw // 无 token，原样返回
	}
	head := raw[:i+len(key)]
	token := raw[i+len(key):]
	// token 可能带后续参数（&...），仅打码 token 部分。
	rest := ""
	if amp := strings.IndexByte(token, '&'); amp >= 0 {
		rest = token[amp:]
		token = token[:amp]
	}
	masked := "****"
	if len(token) >= 4 {
		masked += token[len(token)-4:]
	}
	return head + masked + rest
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
