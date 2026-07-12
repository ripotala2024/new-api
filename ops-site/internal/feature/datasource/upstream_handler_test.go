package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUpstreamCreateThenListMasked 验证 Create → List 契约，SK 明文不外泄。
func TestUpstreamCreateThenListMasked(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"up","base_url":"https://u.com","sk":"sk-xyz","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)
	rec2 := httptest.NewRecorder()
	uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	assert.NotContains(t, rec2.Body.String(), "sk-xyz") // SK 脱敏
	assert.Contains(t, rec2.Body.String(), "up")
}
