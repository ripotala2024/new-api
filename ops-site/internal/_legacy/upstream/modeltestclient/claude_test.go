package modeltestclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClaude_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
			t.Fatalf("path: %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Fatalf("headers missing")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": "Hi"},
				{"type": "text", "text": " there"},
			},
		})
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderClaude, BaseURL: srv.URL, APIKey: "k",
		Model: "claude-3-5-sonnet", Prompt: "p", Timeout: 2 * time.Second,
	})
	if res.StatusCode != 200 || res.Response != "Hi there" {
		t.Fatalf("status=%d response=%q err=%q", res.StatusCode, res.Response, res.ErrorMessage)
	}
}

func TestClaude_BaseURLWithV1Suffix(t *testing.T) {
	got := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	c.Test(context.Background(), TestRequest{
		ProviderType: ProviderClaude, BaseURL: srv.URL + "/v1", APIKey: "k",
		Model: "m", Prompt: "p", Timeout: 2 * time.Second,
	})
	if got != "/v1/messages" {
		t.Fatalf("path: %q", got)
	}
}
