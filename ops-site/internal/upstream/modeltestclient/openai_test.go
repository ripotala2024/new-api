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

func TestOpenAI_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Fatalf("auth header missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": "I am GPT-4o."}},
			},
		})
	}))
	defer srv.Close()

	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderOpenAI,
		BaseURL:      srv.URL,
		APIKey:       "sk-test",
		Model:        "gpt-4o",
		Prompt:       "你是？",
		Timeout:      2 * time.Second,
	})
	if res.StatusCode != 200 {
		t.Fatalf("status: %d, err: %s", res.StatusCode, res.ErrorMessage)
	}
	if !strings.Contains(res.Response, "GPT-4o") {
		t.Fatalf("response: %q", res.Response)
	}
}

func TestOpenAI_Non2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderOpenAI, BaseURL: srv.URL, APIKey: "x",
		Model: "m", Prompt: "p", Timeout: 2 * time.Second,
	})
	if res.StatusCode != 401 {
		t.Fatalf("status: %d", res.StatusCode)
	}
	if !strings.Contains(res.ErrorMessage, "401") {
		t.Fatalf("err: %q", res.ErrorMessage)
	}
	if !strings.Contains(res.RawBody, "invalid api key") {
		t.Fatalf("raw_body lost: %q", res.RawBody)
	}
}

func TestOpenAI_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderOpenAI, BaseURL: srv.URL, APIKey: "x",
		Model: "m", Prompt: "p", Timeout: 50 * time.Millisecond,
	})
	if res.StatusCode != 0 {
		t.Fatalf("expect status 0 on timeout, got %d", res.StatusCode)
	}
	if res.ErrorMessage == "" {
		t.Fatalf("expect error message")
	}
}

func TestOpenAI_TruncatesLongResponse(t *testing.T) {
	long := strings.Repeat("a", 9000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": long}}},
		})
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderOpenAI, BaseURL: srv.URL, APIKey: "x",
		Model: "m", Prompt: "p", Timeout: 2 * time.Second,
	})
	if !strings.HasSuffix(res.Response, "...[truncated]") {
		t.Fatalf("expect truncation suffix, got tail %q", res.Response[len(res.Response)-30:])
	}
}
