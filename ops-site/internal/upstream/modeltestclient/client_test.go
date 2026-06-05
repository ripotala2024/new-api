package modeltestclient

import (
	"context"
	"strings"
	"testing"
)

func TestClient_UnknownProvider(t *testing.T) {
	c := New()
	res := c.Test(context.Background(), TestRequest{ProviderType: "unknown"})
	if res.ErrorMessage == "" || !strings.Contains(res.ErrorMessage, "unsupported") {
		t.Fatalf("expect unsupported error, got %q", res.ErrorMessage)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("abc", 5); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := truncate("abcdefghij", 4); got != "abcd...[truncated]" {
		t.Fatalf("got %q", got)
	}
}
