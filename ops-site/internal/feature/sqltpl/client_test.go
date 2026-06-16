package sqltpl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func TestClientListSendsAuth(t *testing.T) {
	var gotAuth, gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotMethod = r.Method
		_, _ = w.Write([]byte(`{"data":[{"name":"channels_list_all","enabled":true}]}`))
	}))
	defer srv.Close()

	c := newTemplateClient(station.Station{ID: "cn", BaseURL: srv.URL, SK: "sk-XYZ"})
	raw, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk-XYZ" {
		t.Errorf("auth=%q, want Bearer sk-XYZ", gotAuth)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/sql/templates" {
		t.Errorf("got %s %s, want GET /api/sql/templates", gotMethod, gotPath)
	}
	if !strings.Contains(string(raw), "channels_list_all") {
		t.Errorf("body not passed through: %s", raw)
	}
}

func TestClientToggleUsesPatch(t *testing.T) {
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := newTemplateClient(station.Station{ID: "cn", BaseURL: srv.URL, SK: "sk"})
	if _, err := c.Toggle(context.Background(), "foo"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPatch || gotPath != "/api/sql/templates/foo/toggle" {
		t.Errorf("got %s %s, want PATCH /api/sql/templates/foo/toggle", gotMethod, gotPath)
	}
}

func TestClientCreatePostsBody(t *testing.T) {
	var gotMethod string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotBody = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(gotBody)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := newTemplateClient(station.Station{ID: "cn", BaseURL: srv.URL, SK: "sk"})
	if _, err := c.Create(context.Background(), []byte(`{"name":"x"}`)); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method=%s, want POST", gotMethod)
	}
	if !strings.Contains(string(gotBody), `"name":"x"`) {
		t.Errorf("body not forwarded: %s", gotBody)
	}
}

func TestClient5xxReturnsUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	c := newTemplateClient(station.Station{ID: "cn", BaseURL: srv.URL, SK: "sk"})
	_, err := c.List(context.Background())
	ue, ok := err.(*upstream.UpstreamError)
	if !ok {
		t.Fatalf("err type=%T, want *upstream.UpstreamError", err)
	}
	if ue.Station != "cn" || ue.Code != "500" {
		t.Errorf("got station=%q code=%q, want cn/500", ue.Station, ue.Code)
	}
}
