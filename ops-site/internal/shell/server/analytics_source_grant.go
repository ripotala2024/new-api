package server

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

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

func validAnalyticsSourceGrant(raw string) bool {
	if !strings.HasPrefix(raw, "aeg_") || len(raw) != 68 {
		return false
	}
	b, err := hex.DecodeString(raw[4:])
	return err == nil && len(b) == 32 && raw[4:] == hex.EncodeToString(b)
}

// Only the station's already configured management origin receives its PAT.
// The Analytics origin receives only a one-time, page/parent-bound receipt.
// An error never falls back to transmitting a PAT to the Analytics origin.
func requestAnalyticsSourceGrant(ctx context.Context, client *http.Client, st station.Station, payload []byte) (string, error) {
	base, err := url.Parse(strings.TrimRight(st.BaseURL, "/"))
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.Opaque != "" {
		return "", &analyticsTicketError{Code: "LOCAL_CREDENTIAL_INVALID"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(st.BaseURL, "/")+"/api/analytics/embed/grant", bytes.NewReader(payload))
	if err != nil {
		return "", &analyticsTicketError{Code: "LOCAL_CREDENTIAL_INVALID"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+st.SK)
	req.Header.Set("New-Api-User", strconv.Itoa(st.UID))
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := safeClient.Do(req)
	if err != nil {
		return "", &analyticsTicketError{Code: "EMBED_SOURCE_GRANT_UNAVAILABLE"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := "EMBED_SOURCE_GRANT_UNAVAILABLE"
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			code = "EMBED_SOURCE_GRANT_DENIED"
		}
		return "", &analyticsTicketError{Code: code, Status: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	var envelope struct {
		Success bool `json:"success"`
		Data struct { Grant string `json:"grant"` } `json:"data"`
	}
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &envelope) != nil ||
		!envelope.Success || !validAnalyticsSourceGrant(envelope.Data.Grant) {
		return "", &analyticsTicketError{Code: "EMBED_SOURCE_GRANT_UNAVAILABLE"}
	}
	return envelope.Data.Grant, nil
}
