package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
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

func TestWebhook_Send_RequiresHTTPAndDingTalkSuccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    string
	}{
		{"upstream HTTP error", http.StatusBadGateway, `{"errcode":0}`, "HTTP status 502"},
		{"missing code", http.StatusOK, `{"errmsg":"ok"}`, "missing errcode"},
		{"null code", http.StatusOK, `{"errcode":null}`, "missing errcode"},
		{"wrong code type", http.StatusOK, `{"errcode":"0"}`, "decode dingtalk resp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			require.ErrorContains(t, NewWebhook(srv.URL, srv.Client()).Send(context.Background(), "test"), tc.err)
		})
	}
}

func TestNoop_Send_NoError(t *testing.T) {
	if err := (Noop{}).Send(context.Background(), "x"); err != nil {
		t.Fatalf("Noop.Send: %v", err)
	}
}

func TestWebhook_Send_WithSecretSignsURL(t *testing.T) {
	const secret = "SECtest123"
	var gotTimestamp, gotSign string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTimestamp = r.URL.Query().Get("timestamp")
		gotSign = r.URL.Query().Get("sign")
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	d := NewWebhookWithSecret(srv.URL, secret, srv.Client())
	if err := d.Send(context.Background(), "x"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotTimestamp == "" || gotSign == "" {
		t.Fatalf("timestamp/sign 缺失: ts=%q sign=%q", gotTimestamp, gotSign)
	}
	// 用同一时间戳重算签名，验证一致。
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(gotTimestamp + "\n" + secret))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if gotSign != want {
		t.Fatalf("sign 不匹配\n got=%q\nwant=%q", gotSign, want)
	}
}

func TestWebhook_Send_NoSecretNoSignParams(t *testing.T) {
	var hasTs, hasSign bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, hasTs = r.URL.Query()["timestamp"]
		_, hasSign = r.URL.Query()["sign"]
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	d := NewWebhook(srv.URL, srv.Client())
	if err := d.Send(context.Background(), "x"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if hasTs || hasSign {
		t.Fatalf("无 secret 不应附加 timestamp/sign, ts=%v sign=%v", hasTs, hasSign)
	}
}
