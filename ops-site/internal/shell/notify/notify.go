// Package notify 提供钉钉 webhook 共享通知组件。
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// DingTalk 是钉钉通知接口（契约 §4）。
type DingTalk interface {
	Send(ctx context.Context, markdown string) error
}

// Webhook 是 DingTalk 的 webhook 实现。
type Webhook struct {
	url  string
	http *http.Client
}

// NewWebhook 构造 webhook 通知器；httpClient 为 nil 时用 http.DefaultClient。
func NewWebhook(url string, httpClient *http.Client) *Webhook {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Webhook{url: url, http: httpClient}
}

type dingResp struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("dingtalk request: %w", err)
	}
	defer resp.Body.Close()
	var dr dingResp
	if err := json.NewDecoder(resp.Body).Decode(&dr); err != nil {
		return fmt.Errorf("decode dingtalk resp: %w", err)
	}
	if dr.ErrCode != 0 {
		return fmt.Errorf("dingtalk errcode %d: %s", dr.ErrCode, dr.ErrMsg)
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
