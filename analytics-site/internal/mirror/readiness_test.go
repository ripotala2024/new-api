package mirror

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmptyStoreReadyForAdminNotQueries(t *testing.T) {
	store, err := NewStore(t.TempDir(), 128, 0)
	require.NoError(t, err)
	require.Empty(t, store.Current().ID)
	cache := &ResultCache{client: redis.NewClient(&redis.Options{
		MaxRetries: -1,
		Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				_ = server.SetDeadline(time.Now().Add(time.Second))
				ping := []byte("*1\r\n$4\r\nping\r\n")
				got := make([]byte, len(ping))
				if _, err := io.ReadFull(server, got); err == nil && bytes.Equal(got, ping) {
					_, _ = io.WriteString(server, "+PONG\r\n")
				}
			}()
			return client, nil
		},
	})}
	t.Cleanup(cache.Close)
	s := &Server{opt: Options{Mode: "mirror"}, store: store, cache: cache, mux: http.NewServeMux()}
	s.routes(fstest.MapFS{})

	ready := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		return w
	}
	assert.Equal(t, http.StatusOK, ready().Code)

	r := httptest.NewRequest(http.MethodPost, apiPrefix+"/queries", strings.NewReader(`{"category":"common","preset":"today"}`))
	r.AddCookie(&http.Cookie{Name: "analytics_session", Value: s.session()})
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Analytics-Action", "1")
	query := httptest.NewRecorder()
	s.ServeHTTP(query, r)
	assert.Equal(t, http.StatusBadRequest, query.Code)
	assert.JSONEq(t, `{"error":"SNAPSHOT_NOT_READY"}`, query.Body.String())

	cache.Close()
	assert.Equal(t, http.StatusServiceUnavailable, ready().Code)
}
