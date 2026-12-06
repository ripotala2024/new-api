package upstream

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The reserved purpose/parent pair cannot be exchanged for an iframe session.
const traceGrantParent = "https://trace-lookup.invalid"

// Only LogList is credentialed on this client. The embedded Client has no
// station PAT, so another method cannot accidentally forward the PAT.
type traceGrantClient struct {
	*Client
	source *Client
}

func (c *traceGrantClient) LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error) {
	if f.RequestID == "" && f.UpstreamRequestID == "" {
		return nil, 0, &UpstreamError{Station: c.station, Code: "trace_identity_required", Msg: "trace lookup requires a request ID"}
	}
	grant, err := requestTraceGrant(ctx, c.source)
	if err != nil {
		return nil, 0, err
	}
	target := *c.Client
	target.sk = grant
	rows, total, err := target.LogList(ctx, f, page, pageSize)
	if err != nil {
		// No arbitrary upstream response or credential is returned to Ops UI.
		return nil, 0, &UpstreamError{Station: c.station, Code: "trace_lookup_failed", Msg: "analytics trace lookup failed or was denied"}
	}
	return rows, total, nil
}

func requestTraceGrant(ctx context.Context, c *Client) (string, error) {
	fail := func(code, msg string) (string, error) {
		return "", &UpstreamError{Station: c.station, Code: code, Msg: msg}
	}
	base, err := url.Parse(c.baseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.Opaque != "" {
		return fail("trace_source_invalid", "invalid configured trace source")
	}
	body, _ := json.Marshal(map[string]any{"page": "trace-lookup", "parent_origin": traceGrantParent, "bill_write": false})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/analytics/embed/grant", bytes.NewReader(body))
	if err != nil {
		return fail("trace_source_invalid", "invalid configured trace source")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.sk)
	req.Header.Set("New-Api-User", strconv.Itoa(c.uid))
	safe := *c.http
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := safe.Do(req)
	if err != nil {
		return fail("trace_grant_unavailable", "trace authorization unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fail("trace_grant_denied", "source rejected trace authorization")
	}
	if resp.StatusCode != http.StatusOK {
		return fail("trace_grant_unavailable", "trace authorization unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	var envelope struct {
		Success bool `json:"success"`
		Data struct { Grant string `json:"grant"` } `json:"data"`
	}
	if err != nil || len(raw) > 16384 || json.Unmarshal(raw, &envelope) != nil || !envelope.Success ||
		!validTraceGrant(envelope.Data.Grant) {
		return fail("trace_grant_unavailable", "trace authorization unavailable")
	}
	return envelope.Data.Grant, nil
}

func validTraceGrant(raw string) bool {
	if !strings.HasPrefix(raw, "aeg_") || len(raw) != 68 {
		return false
	}
	b, err := hex.DecodeString(raw[4:])
	return err == nil && len(b) == 32 && raw[4:] == hex.EncodeToString(b)
}

var _ Upstream = (*traceGrantClient)(nil)
