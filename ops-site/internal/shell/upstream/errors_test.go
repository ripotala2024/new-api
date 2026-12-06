package upstream

import (
	"net/http"
	"strings"
	"testing"
)

func TestClassifyError(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{http.StatusUnauthorized, "unauthorized"},
		{http.StatusNotFound, "template_missing"},
		{http.StatusBadGateway, "upstream_5xx"},
		{http.StatusInternalServerError, "upstream_5xx"},
	}
	for _, c := range cases {
		err := classifyHTTP("cn", c.status, "boom")
		ue, ok := err.(*UpstreamError)
		if !ok {
			t.Fatalf("status %d: not *UpstreamError: %T", c.status, err)
		}
		if ue.Station != "cn" || ue.Code != c.code {
			t.Fatalf("status %d => %+v, want code %q", c.status, ue, c.code)
		}
	}
}

func TestUpstreamError_Error(t *testing.T) {
	e := &UpstreamError{Station: "cn", Code: "unauthorized", Msg: "SK 失效"}
	if s := e.Error(); !strings.Contains(s, "cn") || !strings.Contains(s, "unauthorized") {
		t.Fatalf("Error() = %q", s)
	}
}

func TestClassifyScopedPATError(t *testing.T) {
	for _, tc := range []struct { status int; upstream, code string }{
		{401, "ACCESS_TOKEN_LEGACY_RETIRED", "legacy_token_retired"},
		{401, "ACCESS_TOKEN_EXPIRED", "access_token_expired"},
		{403, "ACCESS_TOKEN_SCOPE_DENIED", "access_token_scope_denied"},
		{403, "ACCESS_TOKEN_USER_MISMATCH", "access_token_user_mismatch"},
	} {
		err := classifyHTTP("cn", tc.status, `{"success":false,"code":"`+tc.upstream+`","message":"credential rejected"}`)
		ue, ok := err.(*UpstreamError)
		if !ok || ue.Code != tc.code || ue.Msg != "credential rejected" { t.Fatalf("%+v", err) }
	}
}
