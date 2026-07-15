package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryDailyConsume_MergeByDate(t *testing.T) {
	// 上游同一天多条(按 model 分组) → 按 date 合并 sum(quota)/500000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/data/self", r.URL.Path)
		assert.NotEmpty(t, r.URL.Query().Get("start_timestamp"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[
			{"created_at":1752537600,"quota":500000},
			{"created_at":1752537600,"quota":250000},
			{"created_at":1752624000,"quota":1000000}
		]}`))
	}))
	defer srv.Close()
	out, err := QueryDailyConsume(context.Background(), srv.URL, "sk", 1, 1752451200, 1752624000)
	require.NoError(t, err)
	m := map[string]float64{}
	for _, d := range out {
		m[d.Date] += d.QuotaUSD
	}
	assert.InDelta(t, 1.5, m[dayStringUpstream(1752537600)], 1e-9)
	assert.InDelta(t, 2.0, m[dayStringUpstream(1752624000)], 1e-9)
}

func TestQueryDailyConsume_RejectFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"data":[]}`))
	}))
	defer srv.Close()
	_, err := QueryDailyConsume(context.Background(), srv.URL, "sk", 1, 0, 100)
	require.Error(t, err)
}

func TestQueryTotalConsume(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/user/self", r.URL.Path)
		_, _ = w.Write([]byte(`{"success":true,"data":{"used_quota":5000000}}`))
	}))
	defer srv.Close()
	total, err := QueryTotalConsume(context.Background(), srv.URL, "sk", 1)
	require.NoError(t, err)
	assert.InDelta(t, 10.0, total, 1e-9) // 5000000/500000
}

func TestQueryTotalConsume_RejectNegative(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"used_quota":-1}}`))
	}))
	defer srv.Close()
	_, err := QueryTotalConsume(context.Background(), srv.URL, "sk", 1)
	require.Error(t, err)
}
