package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonitorHandler_UpsertConfig(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "t", BaseURL: "https://a.internal", SK: "sk", Enabled: true})
	require.NoError(t, err)

	h := newMonitorHandler(s)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/monitor/config/{id}", h.UpsertConfig)

	body := `{"threshold":22.5,"contact_type":"钉钉","contact":"u1","invoice_type":"月结"}`
	req := httptest.NewRequest(http.MethodPut, "/api/monitor/config/"+itoa(id), strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	cfg, err := s.GetMonitorConfig(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 22.5, cfg.Threshold)
	assert.Equal(t, "钉钉", cfg.ContactType)
	assert.Equal(t, "u1", cfg.Contact)
	assert.Equal(t, "月结", cfg.InvoiceType)
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
