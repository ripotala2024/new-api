package datasource

import (
	"context"
	"encoding/json"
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

// TestMonitorAckSilencesAndListShowsAcked 验证 ack API 生效：gate 拦截 + List 带出 acked 摘要。
func TestMonitorAckSilencesAndListShowsAcked(t *testing.T) {
	store := newIsolatedDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)

	// 造一条活跃告警
	g := newAlertGate(store, nil)
	clock := int64(1000)
	g.now = func() int64 { return clock }
	ok, _ := g.Allow(ctx, id, alertTypeBalance)
	require.True(t, ok)

	// ack API
	mh := newMonitorHandler(store)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/monitor/ack/{id}", mh.Ack)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/monitor/ack/"+itoa(id), nil))
	require.Equal(t, http.StatusOK, rec.Code)

	// ack 后 gate 拦截（门槛早已过也不放行）
	clock += 99999
	ok, _ = g.Allow(ctx, id, alertTypeBalance)
	assert.False(t, ok)

	// List 带出 acked 摘要
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	rec2 := httptest.NewRecorder()
	uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	var resp struct {
		Targets []struct {
			ID     int64 `json:"id"`
			Alerts []struct {
				Type      string `json:"type"`
				SentCount int    `json:"sent_count"`
				Acked     bool   `json:"acked"`
			} `json:"alerts"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp))
	require.Len(t, resp.Targets, 1)
	require.Len(t, resp.Targets[0].Alerts, 1)
	assert.Equal(t, "balance", resp.Targets[0].Alerts[0].Type)
	assert.Equal(t, 1, resp.Targets[0].Alerts[0].SentCount)
	assert.True(t, resp.Targets[0].Alerts[0].Acked)
}

// TestMonitorAckUnknownTarget404 验证不存在的站点 ID 返回 404。
func TestMonitorAckUnknownTarget404(t *testing.T) {
	mh := newMonitorHandler(newIsolatedDSStore(t))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/monitor/ack/{id}", mh.Ack)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/monitor/ack/9999", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
