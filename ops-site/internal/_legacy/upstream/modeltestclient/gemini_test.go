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

func TestGemini_Success(t *testing.T) {
	var capturedKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":generateContent") {
			t.Fatalf("path: %s", r.URL.Path)
		}
		capturedKey = r.URL.Query().Get("key")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{
					{"text": "hello "}, {"text": "gemini"},
				}}},
			},
		})
	}))
	defer srv.Close()
	c := NewWithHTTPClient(srv.Client())
	res := c.Test(context.Background(), TestRequest{
		ProviderType: ProviderGemini, BaseURL: srv.URL, APIKey: "Gkey",
		Model: "gemini-1.5-pro", Prompt: "hi", Timeout: 2 * time.Second,
	})
	if res.StatusCode != 200 || res.Response != "hello gemini" {
		t.Fatalf("status=%d response=%q err=%q", res.StatusCode, res.Response, res.ErrorMessage)
	}
	if capturedKey != "Gkey" {
		t.Fatalf("api key not in query: %s", capturedKey)
	}
}
