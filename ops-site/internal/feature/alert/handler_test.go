package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// TestSendWithOverrideWebhookDoesNotPersist 验证请求体 webhook 仅本次生效，
// 不替换注入的默认 sender（铁律：alert 不入库 webhook，override 绝不污染默认）。
func TestSendWithOverrideWebhookDoesNotPersist(t *testing.T) {
	defaultSpy := &spyNotify{}
	h := NewHandler(defaultSpy)
	var gotURL string
	overrideSpy := &spyNotify{}
	h.senderFor = func(url string) notify.DingTalk {
		gotURL = url
		return overrideSpy
	}
	body := `{"kind":"custom","markdown":"hi","webhook":"https://oapi.dingtalk.com/robot/send?access_token=TEST"}`
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send", strings.NewReader(body)))

	if rr.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rr.Code, rr.Body.String())
	}
	if gotURL != "https://oapi.dingtalk.com/robot/send?access_token=TEST" {
		t.Errorf("override webhook 未生效, gotURL=%q", gotURL)
	}
	// override 走临时 sender。
	if len(overrideSpy.sent) != 1 || overrideSpy.sent[0] != "hi" {
		t.Errorf("override sender 应收到 1 条消息, got=%+v", overrideSpy.sent)
	}
	// 默认 sender 未被使用，h.notify 仍是注入的 defaultSpy（未被 override 替换）。
	if len(defaultSpy.sent) != 0 {
		t.Errorf("默认 sender 不应被使用, got=%+v", defaultSpy.sent)
	}
	if h.notify != defaultSpy {
		t.Error("override 污染了默认 sender（h.notify 被替换）")
	}
}

// TestSendWithoutWebhookUsesDefault 无 override 时走默认注入 sender。
func TestSendWithoutWebhookUsesDefault(t *testing.T) {
	defaultSpy := &spyNotify{}
	h := NewHandler(defaultSpy)
	called := false
	h.senderFor = func(string) notify.DingTalk { called = true; return &spyNotify{} }
	rr := httptest.NewRecorder()
	h.Send(rr, httptest.NewRequest("POST", "/api/send",
		strings.NewReader(`{"kind":"custom","markdown":"### x"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("code=%d", rr.Code)
	}
	if called {
		t.Error("无 webhook 时不应调用 senderFor")
	}
	if len(defaultSpy.sent) != 1 {
		t.Errorf("默认 sender 应收到消息, got=%+v", defaultSpy.sent)
	}
}

func TestMaskWebhook(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"https://oapi.dingtalk.com/robot/send?access_token=abcd1234efgh5678", "https://oapi.dingtalk.com/robot/send?access_token=****5678"},
		{"https://oapi.dingtalk.com/robot/send?access_token=abc", "https://oapi.dingtalk.com/robot/send?access_token=****"},
		{"https://oapi.dingtalk.com/robot/send", "https://oapi.dingtalk.com/robot/send"},
	}
	for _, c := range cases {
		if got := maskWebhook(c.in); got != c.want {
			t.Errorf("maskWebhook(%q)=%q want %q", c.in, got, c.want)
		}
	}
}
