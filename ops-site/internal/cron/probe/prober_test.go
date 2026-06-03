// ops-site/internal/cron/probe/prober_test.go
package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
)

func TestDefaultProber_Probe_Success(t *testing.T) {
	// Mock OpenAI /v1/models endpoint
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth: %s", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"data":[{"id":"gpt-4"}]}`))
	}))
	defer server.Close()

	prober := NewDefaultProber()
	channel := &channelcache.Channel{
		ID:      1,
		Type:    1, // OpenAI
		Key:     "test-key",
		BaseURL: server.URL,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	result := prober.Probe(ctx, channel)

	if result.HTTPStatus != 200 {
		t.Errorf("expected status 200, got %d", result.HTTPStatus)
	}
	if result.ErrorMsg != "" {
		t.Errorf("expected no error, got: %s", result.ErrorMsg)
	}
	if result.DurationMs <= 0 {
		t.Errorf("expected positive duration, got %d", result.DurationMs)
	}
	if result.MetadataJSON == "" {
		t.Error("expected metadata, got empty")
	}
}

func TestDefaultProber_Probe_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"invalid key"}`))
	}))
	defer server.Close()

	prober := NewDefaultProber()
	channel := &channelcache.Channel{
		ID:      1,
		Key:     "bad-key",
		BaseURL: server.URL,
	}

	result := prober.Probe(context.Background(), channel)

	if result.HTTPStatus != 401 {
		t.Errorf("expected status 401, got %d", result.HTTPStatus)
	}
	if result.ErrorMsg == "" {
		t.Error("expected error message")
	}
}

func TestDefaultProber_Probe_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(7 * time.Second) // 触发 context 超时
	}))
	defer server.Close()

	prober := NewDefaultProber()
	channel := &channelcache.Channel{
		ID:      1,
		Key:     "test-key",
		BaseURL: server.URL,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	result := prober.Probe(ctx, channel)

	if result.HTTPStatus != 0 {
		t.Errorf("expected status 0 (timeout), got %d", result.HTTPStatus)
	}
	if result.ErrorMsg == "" {
		t.Error("expected timeout error message")
	}
}

func TestTruncateError(t *testing.T) {
	longMsg := string(make([]byte, 600))
	truncated := truncateError(longMsg, 500)
	if len(truncated) != 500 {
		t.Errorf("expected length 500, got %d", len(truncated))
	}

	shortMsg := "short error"
	notTruncated := truncateError(shortMsg, 500)
	if notTruncated != shortMsg {
		t.Error("short message should not be truncated")
	}
}
