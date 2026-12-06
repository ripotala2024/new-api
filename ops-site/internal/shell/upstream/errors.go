package upstream

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// UpstreamError 归一上游失败：5xx/超时/401 → {Station, Code, Msg}。
type UpstreamError struct{ Station, Code, Msg string }

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("upstream %s: %s: %s", e.Station, e.Code, e.Msg)
}

// classifyHTTP 把主站 HTTP 状态码归一为结构化错误码。
func classifyHTTP(station string, status int, msg string) error {
	// New upstream errors include a stable machine-readable code. Retain the
	// existing unauthorized classification for old stations, but distinguish
	// expiry, retirement, and scope denial for the operator.
	var envelope struct { Code string `json:"code"`; Message string `json:"message"` }
	if json.Unmarshal([]byte(msg), &envelope) == nil {
		var mapped string
		switch envelope.Code {
		case "ACCESS_TOKEN_LEGACY_RETIRED": mapped = "legacy_token_retired"
		case "ACCESS_TOKEN_EXPIRED": mapped = "access_token_expired"
		case "ACCESS_TOKEN_SCOPE_DENIED": mapped = "access_token_scope_denied"
		case "ACCESS_TOKEN_USER_MISMATCH": mapped = "access_token_user_mismatch"
		}
		if mapped != "" && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			return &UpstreamError{Station: station, Code: mapped, Msg: envelope.Message}
		}
	}
	var code string
	switch {
	case status == http.StatusUnauthorized:
		code = "unauthorized"
	case status == http.StatusNotFound:
		code = "template_missing"
	case status >= 500:
		code = "upstream_5xx"
	default:
		code = "upstream_error"
	}
	return &UpstreamError{Station: station, Code: code, Msg: msg}
}
