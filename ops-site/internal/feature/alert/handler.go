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
	notify              notify.DingTalk                          // env 默认通知器
	envWebhook          string                                   // env webhook 原值，仅用于 hint 打码
	envSecretConfigured bool                                     // env secret 是否已配置（仅存布尔，不存原值）
	destinations        map[string]string                        // 兼容期的专用 webhook，仅保留脱敏状态
	destinationSecrets  map[string]bool                          // 专用通道 secret 是否已配置（仅存布尔，不存原值）
	senderFor           func(url, secret string) notify.DingTalk // 按 url+secret 造临时 sender（override 用）
}

// NewHandler 构造 handler。notify 为 nil 时发送降级为不可用。
func NewHandler(n notify.DingTalk) *Handler {
	return &Handler{
		notify:             n,
		destinations:       make(map[string]string),
		destinationSecrets: make(map[string]bool),
		senderFor: func(u, secret string) notify.DingTalk {
			return notify.NewWebhookWithSecret(u, secret, &http.Client{Timeout: 10 * time.Second})
		},
	}
}

// WithDestination 注入一个兼容期的专用 webhook。这里只用于状态展示，绝不返回原值。
func (h *Handler) WithDestination(name, raw string) *Handler {
	if h.destinations == nil {
		h.destinations = make(map[string]string)
	}
	h.destinations[name] = raw
	return h
}

// WithDestinationSecret 记录专用通道的加签密钥是否已配置（绝不保留密钥原值）。
func (h *Handler) WithDestinationSecret(name string, configured bool) *Handler {
	if h.destinationSecrets == nil {
		h.destinationSecrets = make(map[string]bool)
	}
	h.destinationSecrets[name] = configured
	return h
}

// WithEnvWebhook 注入 env webhook 原值（供 WebhookHint 打码展示）。
func (h *Handler) WithEnvWebhook(raw string) *Handler {
	h.envWebhook = raw
	return h
}

// WithEnvSecretConfigured 记录统一通道加签密钥是否已配置（绝不保留密钥原值）。
func (h *Handler) WithEnvSecretConfigured(configured bool) *Handler {
	h.envSecretConfigured = configured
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
	if sender == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未配置钉钉通知通道", "code": "notify_unconfigured"})
		return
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

// Status GET /f/alert/api/status → 返回统一通知中心的配置状态和通知来源。
// 只返回是否配置及脱敏地址，不返回 webhook token 或 Secret。
func (h *Handler) Status(w http.ResponseWriter, _ *http.Request) {
	type sourceItem struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Detail  string `json:"detail"`
		Channel string `json:"channel"`
	}
	type destination struct {
		Configured       bool     `json:"configured"`
		Hint             string   `json:"hint,omitempty"`
		WebhookEnv       string   `json:"webhook_env"`
		SecretEnv        string   `json:"secret_env"`
		SecretConfigured bool     `json:"secret_configured"`
		Active           bool     `json:"active"`
		Note             string   `json:"note,omitempty"`
		Fallback         string   `json:"fallback,omitempty"`
		Purposes         []string `json:"purposes,omitempty"`
	}
	errmonRaw := h.destinations["errmon"]
	billingRaw := h.destinations["billing"]
	errmonConfigured := strings.TrimSpace(errmonRaw) != ""

	sharedPurposes := []string{
		"渠道余额（余额采集与 RPA 登录状态）",
		"用户与令牌余额（额度不足、临期与过期）",
		"延迟预警（按事件收敛后通知）",
		"扣费异常（待核对记录通知）",
		"通知中心测试消息",
	}
	if !errmonConfigured {
		sharedPurposes = append(sharedPurposes, "报错事件（报错专用通道未配置时回落至此）")
	}

	shared := destination{
		Configured:       strings.TrimSpace(h.envWebhook) != "",
		Hint:             maskWebhook(h.envWebhook),
		WebhookEnv:       "OPS_DINGTALK_WEBHOOK",
		SecretEnv:        "OPS_DINGTALK_SECRET",
		SecretConfigured: h.envSecretConfigured,
		Active:           true,
		Note:             "主通知通道，承载全站常规业务告警与测试发送",
		Purposes:         sharedPurposes,
	}
	errmonDest := destination{
		Configured:       errmonConfigured,
		Hint:             maskWebhook(errmonRaw),
		WebhookEnv:       "OPS_ERRMON_DINGTALK_WEBHOOK",
		SecretEnv:        "OPS_ERRMON_DINGTALK_SECRET",
		SecretConfigured: h.destinationSecrets["errmon"],
		Active:           true,
		Note:             "仅报错监控独立分群时使用；留空则自动回落至统一通知通道",
		Fallback:         "未配置时自动使用统一通知通道（OPS_DINGTALK_WEBHOOK）",
		Purposes:         []string{"报错事件（按事件收敛后通知）"},
	}
	billingDest := destination{
		Configured:       strings.TrimSpace(billingRaw) != "",
		Hint:             maskWebhook(billingRaw),
		WebhookEnv:       "OPS_BILLINGALERT_DINGTALK_WEBHOOK",
		SecretEnv:        "OPS_BILLINGALERT_DINGTALK_SECRET",
		SecretConfigured: h.destinationSecrets["billing"],
		Active:           false,
		Note:             "历史遗留变量，当前代码已不再投递到此通道，可直接清理",
		Fallback:         "当前扣费异常告警统一走主通道（OPS_DINGTALK_WEBHOOK）",
		Purposes:         []string{"已停用（扣费异常已并入统一通道）"},
	}

	errmonChannel := "shared"
	if errmonConfigured {
		errmonChannel = "errmon"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"shared":  shared,
		"errmon":  errmonDest,
		"billing": billingDest,
		"sources": []sourceItem{
			{ID: "channel-balance", Title: "渠道余额", Detail: "余额采集与 RPA 登录状态", Channel: "shared"},
			{ID: "user-balance", Title: "用户与令牌余额", Detail: "额度不足、令牌临期与过期", Channel: "shared"},
			{ID: "error", Title: "报错事件", Detail: "按事件收敛后通知", Channel: errmonChannel},
			{ID: "latency", Title: "延迟预警", Detail: "按事件收敛后通知", Channel: "shared"},
			{ID: "billing", Title: "扣费异常", Detail: "待核对记录通知", Channel: "shared"},
			{ID: "degrade", Title: "渠道降级", Detail: "功能重新上线后接入统一通道", Channel: "shared"},
		},
	})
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
