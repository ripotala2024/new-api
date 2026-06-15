package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebhook_Send_PostsMarkdown(t *testing.T) {
	var body struct {
		MsgType  string `json:"msgtype"`
		Markdown struct {
			Text string `json:"text"`
		} `json:"markdown"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	d := NewWebhook(srv.URL, srv.Client())
	if err := d.Send(context.Background(), "## 告警\n余额不足"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if body.MsgType != "markdown" || body.Markdown.Text != "## 告警\n余额不足" {
		t.Fatalf("body = %+v", body)
	}
}

func TestWebhook_Send_ErrcodeNonZeroFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":310000,"errmsg":"keyword not found"}`))
	}))
	defer srv.Close()
	d := NewWebhook(srv.URL, srv.Client())
	if err := d.Send(context.Background(), "x"); err == nil {
		t.Fatal("expected error on errcode!=0")
	}
}

func TestNoop_Send_NoError(t *testing.T) {
	if err := (Noop{}).Send(context.Background(), "x"); err != nil {
		t.Fatalf("Noop.Send: %v", err)
	}
}
