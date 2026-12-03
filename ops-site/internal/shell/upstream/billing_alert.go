package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// BillingAlertAPI 是业务站管理员 REST 的可选能力。
type BillingAlertAPI interface {
	BillingAlerts(context.Context, int64, int64, int64) (BillingAlertPage, error)
	ReconcileBilling(context.Context, string) (BillingResult, error)
	AdjustBilling(context.Context, BillingAdjustment) (BillingResult, error)
}

type BillingAlertRow struct {
	CreatedAt  int64  `json:"created_at"`
	RequestID  string `json:"request_id"`
	UpstreamID string `json:"upstream_request_id"`
	Model      string `json:"model_name"`
	Quota      int64  `json:"quota"`
	Input      int64  `json:"prompt_tokens"`
	Output     int64  `json:"completion_tokens"`
	Status     string `json:"usage_backfill_status"`
	Other      string `json:"other"`
}
type BillingAlertPage struct {
	Items   []BillingAlertRow `json:"items"`
	HasMore bool              `json:"has_more"`
	Next    int64             `json:"next_after_id"`
}
type BillingAdjustment struct {
	RequestID     string `json:"request_id"`
	Amount        string `json:"amount_usd"`
	Input         *int64 `json:"input_tokens"`
	Cache         *int64 `json:"cache_tokens"`
	CacheCreation *int64 `json:"cache_creation_tokens,omitempty"`
	Output        *int64 `json:"output_tokens,omitempty"`
}
type BillingTokens struct {
	Input         int64  `json:"input_tokens"`
	Cache         int64  `json:"cache_tokens"`
	CacheCreation int64  `json:"cache_creation_tokens"`
	Output        *int64 `json:"output_tokens,omitempty"`
}

type BillingResult struct {
	Status           string         `json:"status"`
	FinancialApplied bool           `json:"financial_applied"`
	AlreadyApplied   bool           `json:"already_applied"`
	OriginalTokens   *BillingTokens `json:"original_tokens,omitempty"`
	CorrectedTokens  *BillingTokens `json:"corrected_tokens,omitempty"`
	Receipt          struct {
		ID         int64  `json:"id"`
		RequestID  string `json:"request_id"`
		OldQuota   int64  `json:"old_quota"`
		NewQuota   int64  `json:"new_quota"`
		LogUpdated bool   `json:"log_updated"`
	} `json:"receipt"`
}

func (c *Client) BillingAlerts(ctx context.Context, start, end, after int64) (BillingAlertPage, error) {
	q := url.Values{"start_timestamp": {strconv.FormatInt(start, 10)}, "end_timestamp": {strconv.FormatInt(end, 10)}, "after_id": {strconv.FormatInt(after, 10)}, "limit": {"100"}}
	var page BillingAlertPage
	err := c.billingREST(ctx, http.MethodGet, "/api/log/usage_backfill/failed?"+q.Encode(), nil, &page)
	return page, err
}
func (c *Client) ReconcileBilling(ctx context.Context, id string) (BillingResult, error) {
	var result BillingResult
	err := c.billingREST(ctx, http.MethodPost, "/api/log/usage_backfill/reconcile", map[string]string{"request_id": id}, &result)
	return result, err
}
func (c *Client) AdjustBilling(ctx context.Context, body BillingAdjustment) (BillingResult, error) {
	var result BillingResult
	err := c.billingREST(ctx, http.MethodPost, "/api/log/usage_adjustment", body, &result)
	return result, err
}
func (c *Client) billingREST(ctx context.Context, method, path string, body, out any) error {
	data, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

var _ BillingAlertAPI = (*Client)(nil)
