package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type dingtalkChannel struct {
	secrets secretGetter
	client  *http.Client
}

func (d *dingtalkChannel) Name() string { return "dingtalk" }

func (d *dingtalkChannel) Send(ctx context.Context, event Event) error {
	webhookURL, err := d.secrets.Get(ctx, "alert.dingtalk.webhook_url")
	if err != nil {
		return fmt.Errorf("dingtalk: get webhook_url: %w", err)
	}
	secret, _ := d.secrets.Get(ctx, "alert.dingtalk.secret")

	finalURL := webhookURL
	if secret != "" {
		ts := time.Now().UnixMilli()
		sign := dingtalkSign(secret, ts)
		finalURL = fmt.Sprintf("%s&timestamp=%d&sign=%s", webhookURL, ts, url.QueryEscape(sign))
	}

	body, _ := common.Marshal(map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": event.Title,
			"text":  event.Body,
		},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, finalURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("dingtalk: http %d", resp.StatusCode)
	}
	return nil
}

func dingtalkSign(secret string, tsMs int64) string {
	msg := fmt.Sprintf("%d\n%s", tsMs, secret)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
