package alert

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// Handler alert 测试发送页：预览各类告警 markdown + 经钉钉 webhook 发测试消息。
type Handler struct {
	notify     notify.DingTalk                          // env 默认通知器
	envWebhook string                                   // env webhook 原值，仅用于 hint 打码
	senderFor  func(url, secret string) notify.DingTalk // 按 url+secret 造临时 sender（override 用）
}

// NewHandler 构造 handler。notify 为 nil 时发送降级为不可用。
func NewHandler(n notify.DingTalk) *Handler {
	return &Handler{
		notify: n,
		senderFor: func(u, secret string) notify.DingTalk {
			return notify.NewWebhookWithSecret(u, secret, &http.Client{Timeout: 10 * time.Second})
		},
	}
}

// WithEnvWebhook 注入 env webhook 原值（供 WebhookHint 打码展示）。
func (h *Handler) WithEnvWebhook(raw string) *Handler {
	h.envWebhook = raw
	return h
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
	// override：本次临时 webhook + 加签密钥，留空用 env 默认；均不持久化。
	Webhook string `json:"webhook"`
	Secret  string `json:"secret"`
}

// render 把请求渲染成最终 markdown。
func (req previewReq) render() string {
	switch req.Kind {
	case "balance":
		// 预览按首报渲染（seq=1），与真实第一条告警一致。
		return BalanceMarkdown(req.Target, req.Balance, req.Threshold, 1)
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
// req.webhook 非空时用临时 sender 发（不持久化），否则用 env 默认通知器。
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
	sender := h.notify
	if wh := strings.TrimSpace(req.Webhook); wh != "" {
		if err := validateDingTalkURL(wh); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_webhook"})
			return
		}
		sender = h.senderFor(wh, strings.TrimSpace(req.Secret))
	}
	if err := sender.Send(r.Context(), md); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "send_failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "markdown": md})
}

// WebhookHint GET /f/alert/api/webhook-hint → 返回 env webhook 打码串供 UI 提示。
func (h *Handler) WebhookHint(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"hint": maskWebhook(h.envWebhook)})
}

// validateDingTalkURL 仅放行 https://oapi.dingtalk.com 域，挡 SSRF。
func validateDingTalkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("webhook URL 解析失败")
	}
	if u.Scheme != "https" || u.Hostname() != "oapi.dingtalk.com" {
		return fmt.Errorf("webhook 仅允许 https://oapi.dingtalk.com 域")
	}
	return nil
}

// maskWebhook 打码 access_token：保留协议+host+path，token 仅留尾 4 位。
func maskWebhook(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	if tok := q.Get("access_token"); tok != "" {
		masked := "****"
		if len(tok) > 4 {
			masked = "****" + tok[len(tok)-4:]
		}
		q.Set("access_token", masked)
		u.RawQuery = q.Encode()
	}
	// url.Values.Encode 会转义 *，还原为可读形态。
	return strings.ReplaceAll(u.String(), "%2A", "*")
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
