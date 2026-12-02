package alert

import (
	"net/http"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，把统一通知中心挂到 /f/alert/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 alert feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "alert" }
func (f *Feature) Title() string { return "通知中心" }

// Mount 挂载预览/发送/webhook-hint API + 内嵌 UI。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = NewHandler(deps.Notify).
		WithEnvWebhook(os.Getenv("OPS_DINGTALK_WEBHOOK")).
		WithDestination("errmon", os.Getenv("OPS_ERRMON_DINGTALK_WEBHOOK")).
		WithDestination("billing", os.Getenv("OPS_BILLINGALERT_DINGTALK_WEBHOOK"))
	r.Handle(http.MethodPost, "/api/preview", f.h.Preview)
	r.Handle(http.MethodPost, "/api/send", f.h.Send)
	r.Handle(http.MethodGet, "/api/webhook-hint", f.h.WebhookHint)
	r.Handle(http.MethodGet, "/api/status", f.h.Status)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
