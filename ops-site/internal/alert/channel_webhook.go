package alert

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type webhookChannel struct {
	secrets secretGetter
	client  *http.Client
}

func (w *webhookChannel) Name() string { return "webhook" }

func (w *webhookChannel) Send(ctx context.Context, event Event) error {
	webhookURL, err := w.secrets.Get(ctx, "alert.webhook.url")
	if err != nil || webhookURL == "" {
		return fmt.Errorf("webhook: url not configured")
	}
	secret, _ := w.secrets.Get(ctx, "alert.webhook.secret")

	body, _ := common.Marshal(map[string]any{
		"rule_id":  event.RuleID,
		"severity": event.Severity,
		"title":    event.Title,
		"body":     event.Body,
		"ts":       time.Now().Unix(),
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", secret)
	}

	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook: http %d", resp.StatusCode)
	}
	return nil
}
