package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

type spyNotify struct {
	sent []string
	err  error
}

func (s *spyNotify) Send(_ context.Context, md string) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, md)
	return nil
}

func TestHandler_PreviewBalance(t *testing.T) {
	h := NewHandler(&spyNotify{})
	rr := httptest.NewRecorder()
	h.Preview(rr, httptest.NewRequest("POST", "/api/preview",
		strings.NewReader(`{"kind":"balance","target":"国内站","balance":3.5,"threshold":10}`)))
	if rr.Code != 200 {
		t.Fatalf("code %d", rr.Code)
	}
	var resp struct {
		Markdown string `json:"markdown"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !strings.Contains(resp.Markdown, "余额不足") || !strings.Contains(resp.Markdown, "国内站") {
		t.Fatalf("unexpected markdown: %q", resp.Markdown)
	}
}

func TestHandler_PreviewDegrade(t *testing.T) {
	h := NewHandler(&spyNotify{})
	rr := httptest.NewRecorder()
	h.Preview(rr, httptest.NewRequest("POST", "/api/preview",
		strings.NewReader(`{"kind":"degrade","rule_name":"R1","channel_id":42,"action":"disable","actual":5}`)))
	var resp struct {
		Markdown string `json:"markdown"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !strings.Contains(resp.Markdown, "渠道降级命中") || !strings.Contains(resp.Markdown, "42") {
		t.Fatalf("unexpected markdown: %q", resp.Markdown)
	}
}

func TestHandler_SendSuccess(t *testing.T) {
	spy := &spyNotify{}
	h := NewHandler(spy)
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### hi"}`)))
	if rr.Code != 200 {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if len(spy.sent) != 1 || spy.sent[0] != "### hi" {
		t.Fatalf("want 1 sent message, got %+v", spy.sent)
	}
}

func TestHandler_SendEmptyRejected(t *testing.T) {
	spy := &spyNotify{}
	h := NewHandler(spy)
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for empty, got %d", rr.Code)
	}
	if len(spy.sent) != 0 {
		t.Fatal("empty markdown must not be sent")
	}
}

func TestHandler_SendFailurePropagates(t *testing.T) {
	spy := &spyNotify{err: errors.New("webhook 500")}
	h := NewHandler(spy)
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### x"}`)))
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("want 502, got %d", rr.Code)
	}
}

// TestHandler_SendOverrideWebhook 验证请求体 webhook 仅本次生效，不污染默认 Notify。
func TestHandler_SendOverrideWebhook(t *testing.T) {
	def := &spyNotify{}
	override := &spyNotify{}
	var gotURL, gotSecret string
	h := NewHandler(def)
	h.senderFor = func(url, secret string) notify.DingTalk {
		gotURL = url
		gotSecret = secret
		return override
	}
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### hi","webhook":"https://oapi.dingtalk.com/robot/send?access_token=TEST","secret":"SECxyz"}`)))
	if rr.Code != 200 {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if gotURL != "https://oapi.dingtalk.com/robot/send?access_token=TEST" {
		t.Errorf("override webhook 未生效, gotURL=%q", gotURL)
	}
	if gotSecret != "SECxyz" {
		t.Errorf("override secret 未传递, gotSecret=%q", gotSecret)
	}
	if len(override.sent) != 1 {
		t.Errorf("override sender 应收到 1 条, got %d", len(override.sent))
	}
	if len(def.sent) != 0 {
		t.Errorf("默认 Notify 不应被使用, got %d", len(def.sent))
	}
}

// TestHandler_SendOverrideRejectsNonDingTalk 验证非钉钉域 URL 被拒（SSRF 防护）。
func TestHandler_SendOverrideRejectsNonDingTalk(t *testing.T) {
	def := &spyNotify{}
	h := NewHandler(def)
	called := false
	h.senderFor = func(string, string) notify.DingTalk { called = true; return &spyNotify{} }
	for _, bad := range []string{
		`http://oapi.dingtalk.com/robot/send`,           // 非 https
		`https://evil.com/robot/send`,                   // 非钉钉域
		`https://oapi.dingtalk.com.evil.com/robot/send`, // 同源前缀混淆
		`https://127.0.0.1/robot/send`,                  // 内网
		`not-a-url`,                                     // 非法 URL
	} {
		rr := httptest.NewRecorder()
		h.Send(rr, httptest.NewRequest("POST", "/api/send",
			strings.NewReader(`{"kind":"custom","markdown":"### x","webhook":"`+bad+`"}`)))
		if rr.Code != http.StatusBadRequest {
			t.Errorf("URL %q 应被拒(400), got %d", bad, rr.Code)
		}
	}
	if called {
		t.Error("非法 URL 不应触发 senderFor")
	}
	if len(def.sent) != 0 {
		t.Error("非法 URL 不应走默认 Notify")
	}
}

// TestHandler_WebhookHintMasks 验证 env webhook 打码：保留 host，token 仅留尾 4 位。
func TestHandler_WebhookHintMasks(t *testing.T) {
	h := NewHandler(&spyNotify{})
	h.envWebhook = "https://oapi.dingtalk.com/robot/send?access_token=0b8ba4cb86221dbcf8bd13ca01148d21a4ec6fd4998d33c6bc67ec4e00f0efb6"
	rr := httptest.NewRecorder()
	h.WebhookHint(rr, httptest.NewRequest("GET", "/api/webhook-hint", nil))
	if rr.Code != 200 {
		t.Fatalf("code %d", rr.Code)
	}
	var resp struct {
		Hint string `json:"hint"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !strings.Contains(resp.Hint, "oapi.dingtalk.com") {
		t.Errorf("hint 应保留 host, got %q", resp.Hint)
	}
	if !strings.HasSuffix(resp.Hint, "efb6") {
		t.Errorf("hint 应保留 token 尾 4 位, got %q", resp.Hint)
	}
	if strings.Contains(resp.Hint, "0b8ba4cb") {
		t.Errorf("hint 不应暴露 token 主体, got %q", resp.Hint)
	}
}

func TestHandler_StatusMasksDestinations(t *testing.T) {
	h := NewHandler(&spyNotify{}).
		WithEnvWebhook("https://oapi.dingtalk.com/robot/send?access_token=shared-token-1234").
		WithEnvSecretConfigured(true).
		WithDestination("errmon", "https://oapi.dingtalk.com/robot/send?access_token=err-token-5678").
		WithDestinationSecret("errmon", true)
	rr := httptest.NewRecorder()
	h.Status(rr, httptest.NewRequest("GET", "/api/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "1234") || !strings.Contains(body, "5678") {
		t.Fatalf("status should keep token suffixes: %s", body)
	}
	for _, leaked := range []string{"shared-token-", "err-token-"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("status leaked token body %q: %s", leaked, body)
		}
	}
	for _, expected := range []string{
		"channel-balance", "报错事件",
		"OPS_DINGTALK_WEBHOOK", "OPS_DINGTALK_SECRET",
		"OPS_ERRMON_DINGTALK_WEBHOOK", "OPS_ERRMON_DINGTALK_SECRET",
		"OPS_BILLINGALERT_DINGTALK_WEBHOOK", "OPS_BILLINGALERT_DINGTALK_SECRET",
		`"secret_configured":true`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("status missing %q: %s", expected, body)
		}
	}
}

func TestHandler_SendWithoutNotifierReturnsUnavailable(t *testing.T) {
	h := NewHandler(nil)
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### x"}`)))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rr.Code)
	}
}

type alertTestRouter struct{ *http.ServeMux }

func (r alertTestRouter) Handle(method, path string, h http.HandlerFunc) {
	r.HandleFunc(method+" /f/alert"+path, h)
}

func TestFeatureMountRedirectsPageToAppAndServesAPI(t *testing.T) {
	t.Setenv("OPS_DINGTALK_WEBHOOK", "https://oapi.dingtalk.com/robot/send?access_token=secret-token-9999")
	spy := &spyNotify{}
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(alertTestRouter{mux}, shell.Deps{Notify: spy})

	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/f/alert/", nil))
	require.Equal(t, http.StatusFound, page.Code)
	assert.Equal(t, "/app/#%2Ff%2Falert%2F", page.Header().Get("Location"))

	statusResp := httptest.NewRecorder()
	mux.ServeHTTP(statusResp, httptest.NewRequest(http.MethodGet, "/f/alert/api/status", nil))
	require.Equal(t, http.StatusOK, statusResp.Code)
	assert.Contains(t, statusResp.Body.String(), "9999")
	assert.NotContains(t, statusResp.Body.String(), "secret-token-")

	hintResp := httptest.NewRecorder()
	mux.ServeHTTP(hintResp, httptest.NewRequest(http.MethodGet, "/f/alert/api/webhook-hint", nil))
	require.Equal(t, http.StatusOK, hintResp.Code)
	assert.Contains(t, hintResp.Body.String(), "9999")

	previewResp := httptest.NewRecorder()
	mux.ServeHTTP(previewResp, httptest.NewRequest(http.MethodPost, "/f/alert/api/preview",
		strings.NewReader(`{"kind":"custom","markdown":"### hello"}`)))
	require.Equal(t, http.StatusOK, previewResp.Code)
	assert.Contains(t, previewResp.Body.String(), "### hello")

	sendResp := httptest.NewRecorder()
	mux.ServeHTTP(sendResp, httptest.NewRequest(http.MethodPost, "/f/alert/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### hello"}`)))
	require.Equal(t, http.StatusOK, sendResp.Code)
	require.Len(t, spy.sent, 1)
	assert.Equal(t, "### hello", spy.sent[0])
}
