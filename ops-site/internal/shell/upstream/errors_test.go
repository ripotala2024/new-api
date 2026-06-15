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
