package upstream

import (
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
