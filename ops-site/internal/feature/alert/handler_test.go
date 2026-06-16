package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
