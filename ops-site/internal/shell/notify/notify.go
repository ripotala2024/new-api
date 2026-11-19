// Package notify 提供钉钉 webhook 共享通知组件。
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DingTalk 是钉钉通知接口（契约 §4）。
type DingTalk interface {
	Send(ctx context.Context, markdown string) error
}

// Webhook 是 DingTalk 的 webhook 实现。secret 非空时启用加签（HMAC-SHA256）。
type Webhook struct {
	url    string
	secret string
	http   *http.Client
}

// NewWebhook 构造 webhook 通知器；httpClient 为 nil 时用 http.DefaultClient。
func NewWebhook(url string, httpClient *http.Client) *Webhook {
	return NewWebhookWithSecret(url, "", httpClient)
}

// NewWebhookWithSecret 构造带加签密钥的 webhook 通知器；secret 为空等同 NewWebhook。
func NewWebhookWithSecret(url, secret string, httpClient *http.Client) *Webhook {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Webhook{url: url, secret: secret, http: httpClient}
}

type dingResp struct {
	ErrCode *int   `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

// signedURL 在 secret 非空时为 url 追加 timestamp + sign（钉钉加签规范）。
func (w *Webhook) signedURL() string {
	if w.secret == "" {
		return w.url
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	mac := hmac.New(sha256.New, []byte(w.secret))
	mac.Write([]byte(ts + "\n" + w.secret))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	sep := "?"
	if strings.Contains(w.url, "?") {
		sep = "&"
	}
	return w.url + sep + "timestamp=" + ts + "&sign=" + url.QueryEscape(sign)
}

// Send 以 markdown 形式推送到钉钉群。
func (w *Webhook) Send(ctx context.Context, markdown string) error {
	payload := map[string]any{
		"msgtype":  "markdown",
		"markdown": map[string]string{"title": "ops 告警", "text": markdown},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.signedURL(), bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("dingtalk request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("dingtalk HTTP status %d", resp.StatusCode)
	}
	var dr dingResp
	if err := json.NewDecoder(resp.Body).Decode(&dr); err != nil {
		return fmt.Errorf("decode dingtalk resp: %w", err)
	}
	if dr.ErrCode == nil {
		return fmt.Errorf("dingtalk response is missing errcode")
	}
	if *dr.ErrCode != 0 {
		return fmt.Errorf("dingtalk errcode %d: %s", *dr.ErrCode, dr.ErrMsg)
	}
	return nil
}

// Noop 是空实现，未配 webhook 时使用，Send 直接返回 nil。
type Noop struct{}

// Send 不做任何事。
func (Noop) Send(context.Context, string) error { return nil }

var (
	_ DingTalk = (*Webhook)(nil)
	_ DingTalk = Noop{}
)
