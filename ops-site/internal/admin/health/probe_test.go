package health

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbeAdminToken_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/user/self" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(200)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    map[string]interface{}{"id": 1, "role": 100},
		})
	}))
	defer srv.Close()

	healthy, reason := ProbeAdminToken(context.Background(), srv.URL, "valid-tok", "1", 3*time.Second)
	if !healthy {
		t.Errorf("expected healthy=true, got false (reason=%s)", reason)
	}
	if reason != "" {
		t.Errorf("expected empty reason on success, got '%s'", reason)
	}
}

func TestProbeAdminToken_401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}))
	defer srv.Close()

	healthy, reason := ProbeAdminToken(context.Background(), srv.URL, "bad-tok", "1", 3*time.Second)
	if healthy {
		t.Errorf("expected healthy=false on 401")
	}
	if !strings.Contains(reason, "401") {
		t.Errorf("expected reason to contain '401', got '%s'", reason)
	}
}

func TestProbeAdminToken_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	healthy, reason := ProbeAdminToken(context.Background(), srv.URL, "tok", "1", 100*time.Millisecond)
	// timeout → unknown，保持 healthy=true
	if !healthy {
		t.Errorf("expected healthy=true on timeout (unknown), got false")
	}
	if reason == "" {
		t.Errorf("expected non-empty reason on timeout")
	}
}

func TestProbeAdminToken_5xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	}))
	defer srv.Close()

	healthy, reason := ProbeAdminToken(context.Background(), srv.URL, "tok", "1", 3*time.Second)
	if !healthy {
		t.Errorf("expected healthy=true on 5xx (unknown)")
	}
	if !strings.Contains(reason, "503") {
		t.Errorf("expected reason to contain '503', got '%s'", reason)
	}
}
