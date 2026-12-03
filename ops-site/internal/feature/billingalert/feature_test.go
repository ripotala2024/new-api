package billingalert

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testRouter struct{ *http.ServeMux }

func (r testRouter) Handle(method, path string, h http.HandlerFunc) {
	r.HandleFunc(method+" /f/billingalert"+path, h)
}

type testNotice struct {
	messages []string
	fail     bool
}

func (n *testNotice) Send(_ context.Context, text string) error {
	n.messages = append(n.messages, text)
	if n.fail {
		return errors.New("发送失败")
	}
	return nil
}

func billingFixture(t *testing.T, server http.Handler) (featureRuntime, *http.ServeMux) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err = db.Exec(ddl)
		require.NoError(t, err)
	}
	remote := httptest.NewServer(server)
	t.Cleanup(remote.Close)
	deps := shell.Deps{Stations: station.New([]station.Station{{ID: "main", IsMain: true}, {ID: "branch", Name: "业务站"}}, "main"),
		Upstream: func(id string) upstream.Upstream { return upstream.NewClient(id, remote.URL, id, 7, remote.Client()) },
		LocalDB:  func(string) *sql.DB { return db }, Actor: func(*http.Request) string { return "operator" }}
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(testRouter{mux}, deps)
	require.Len(t, f.Jobs(), 1)
	return featureRuntime{store: store{db: db}, deps: deps}, mux
}

func TestPollBusinessOnlyAndRetryNotice(t *testing.T) {
	var cursors []string
	f, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer branch", r.Header.Get("Authorization"))
		assert.Equal(t, "7", r.Header.Get("New-Api-User"))
		assert.Equal(t, "/api/log/usage_backfill/failed", r.URL.Path)
		cursor := r.URL.Query().Get("after_id")
		cursors = append(cursors, cursor)
		fmt.Fprintf(w, `{"success":true,"data":{"items":[{"request_id":"req-1","model_name":"model","quota":500,"usage_backfill_status":"warning","other":"{\"admin_info\":{\"usage_backfill\":{\"upstream_stream_abnormal\":true,\"upstream_stream_end_reason\":\"client_gone\"}}}"}],"has_more":%t,"next_after_id":42}}`, cursor == "0")
	}))
	notifier := &testNotice{fail: true}
	f.deps.BillingAlertNotify = notifier
	require.NoError(t, f.run(context.Background()))
	require.NoError(t, f.run(context.Background()))
	require.GreaterOrEqual(t, len(cursors), 2)
	assert.Equal(t, []string{"0", "42"}, cursors[:2])
	require.Len(t, notifier.messages, 2)
	assert.Contains(t, notifier.messages[0], "上游流异常 client_gone")
	notifier.fail = false
	require.NoError(t, f.run(context.Background()))
	require.NoError(t, f.run(context.Background()))
	assert.Len(t, notifier.messages, 3)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/f/billingalert/api/records?station=branch", nil))
	require.Equal(t, 200, w.Code)
	assert.Equal(t, 1, strings.Count(w.Body.String(), `"request_id":"req-1"`))
	assert.Contains(t, w.Body.String(), `"upstream_abnormal":true`)
}

func TestNotificationThresholdUsesOriginalUSDAndKeepsPendingRecords(t *testing.T) {
	f, mux := billingFixture(t, http.NotFoundHandler())
	ctx := context.Background()
	notifier := &testNotice{}
	f.deps.BillingAlertNotify = notifier
	const configPath = "/f/billingalert/api/notification-config"
	readConfig := func() string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, configPath, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		return rec.Body.String()
	}
	putConfig := func(body string) int {
		req := httptest.NewRequest(http.MethodPut, configPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}

	assert.JSONEq(t, `{"min_amount_usd":"0"}`, readConfig())
	require.Equal(t, http.StatusOK, putConfig(`{"min_amount_usd":"0.10"}`))
	for _, body := range []string{`{}`, `{"min_amount_usd":"-1"}`, `{"min_amount_usd":"0.0000001"}`} {
		assert.Equal(t, http.StatusBadRequest, putConfig(body))
	}
	assert.JSONEq(t, `{"min_amount_usd":"0.10"}`, readConfig())

	// Low-value records queued before a matching record must not consume the notification batch.
	for i := range 11 {
		require.NoError(t, f.ingest(ctx, "branch", alert{RequestID: fmt.Sprintf("below-%d", i), Quota: 500, Unit: 10000}))
	}
	for _, a := range []alert{
		{RequestID: "exactly-at-threshold", Quota: 500, Unit: 5000},
		{RequestID: "legacy-no-rate", Quota: 500},
		{RequestID: "above-threshold", Quota: 500, Unit: 2500},
	} {
		require.NoError(t, f.ingest(ctx, "branch", a))
	}

	require.NoError(t, f.push(ctx, "branch", "业务站"))
	require.Len(t, notifier.messages, 1)
	assert.Contains(t, notifier.messages[0], "above-threshold")
	for _, requestID := range []string{"below-", "exactly-at-threshold", "legacy-no-rate"} {
		assert.NotContains(t, notifier.messages[0], requestID)
	}
	require.NoError(t, f.push(ctx, "branch", "业务站"))
	assert.Len(t, notifier.messages, 1)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/billingalert/api/records?station=branch", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "exactly-at-threshold")
	assert.Contains(t, rec.Body.String(), "legacy-no-rate")

	require.Equal(t, http.StatusOK, putConfig(`{"min_amount_usd":"0"}`))
	require.NoError(t, f.push(ctx, "branch", "业务站"))
	require.NoError(t, f.push(ctx, "branch", "业务站"))
	require.Len(t, notifier.messages, 3)
	assert.Contains(t, notifier.messages[2], "exactly-at-threshold")
	assert.Contains(t, notifier.messages[2], "legacy-no-rate")
	assert.NotContains(t, notifier.messages[2], "above-threshold")
}

func TestPollResumesFullWindowAfterPageBudgetAndFailure(t *testing.T) {
	var calls atomic.Int64
	f, _ := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		query := r.URL.Query()
		switch {
		case call <= 52:
			assert.Equal(t, "880", query.Get("start_timestamp"))
			assert.Equal(t, "1000", query.Get("end_timestamp"))
			assert.Equal(t, strconv.FormatInt(min(call-1, 50), 10), query.Get("after_id"))
			if call == 51 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			id := min(call, 51)
			fmt.Fprintf(w, `{"success":true,"data":{"items":[{"request_id":"req-%d","quota":100,"usage_backfill_status":"failed"}],"has_more":%t,"next_after_id":%d}}`, id, call <= 50, id)
		default:
			assert.Equal(t, "940", query.Get("start_timestamp"))
			assert.Equal(t, "1120", query.Get("end_timestamp"))
			assert.Equal(t, "0", query.Get("after_id"))
			fmt.Fprint(w, `{"success":true,"data":{"items":[],"has_more":false}}`)
		}
	}))

	ctx := context.Background()
	require.NoError(t, f.poll(ctx, "branch", 1000))
	assert.EqualValues(t, 50, calls.Load())
	require.Error(t, f.poll(ctx, "branch", 1060))
	require.NoError(t, f.poll(ctx, "branch", 1120))
	require.NoError(t, f.poll(ctx, "branch", 1120))
	assert.EqualValues(t, 53, calls.Load())
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM billing_alert WHERE station='branch'`).Scan(&count))
	assert.Equal(t, 51, count)
}

func TestPendingPagesSortByOccurrenceAndOriginalCharge(t *testing.T) {
	f, mux := billingFixture(t, http.NotFoundHandler())
	ctx := context.Background()
	for i := 1; i <= pageSize; i++ {
		require.NoError(t, f.ingest(ctx, "branch", alert{RequestID: fmt.Sprint(i), CreatedAt: 200, Quota: 500, Unit: 500}))
	}
	for _, a := range []alert{
		{RequestID: "low", CreatedAt: 300, Quota: 1000, Unit: 2000},
		{RequestID: "high", CreatedAt: 100, Quota: 100, Unit: 40},
		{RequestID: "legacy", CreatedAt: 400, Quota: 9000},
	} {
		require.NoError(t, f.ingest(ctx, "branch", a))
	}
	for _, test := range []struct{ sort, order, first, nextFirst, last string }{
		{"time", "asc", "high", "1", "legacy"}, {"time", "desc", "legacy", "2", "high"},
		{"amount", "asc", "low", "1", "legacy"}, {"amount", "desc", "high", "1", "legacy"},
	} {
		t.Run(test.sort+"-"+test.order, func(t *testing.T) {
			path := "/f/billingalert/api/records?station=branch&sort=" + test.sort + "&order=" + test.order
			get := func(path string) ([]alert, int64) {
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				require.Equal(t, 200, w.Code, w.Body.String())
				var page struct {
					Items []alert `json:"items"`
					Next  int64   `json:"next"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
				return page.Items, page.Next
			}
			first, next := get(path)
			require.Len(t, first, pageSize)
			assert.Equal(t, test.first, first[0].RequestID)
			second, end := get(fmt.Sprintf("%s&before=%d", path, next))
			require.Len(t, second, 3)
			assert.Equal(t, test.nextFirst, second[0].RequestID)
			assert.Equal(t, test.last, second[2].RequestID)
			assert.Zero(t, end)
		})
	}
}

func TestZeroChargeAndDismissedAlertsLeaveQueueAndNotifications(t *testing.T) {
	var calls atomic.Int64
	f, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	ctx := context.Background()
	require.NoError(t, f.ingest(ctx, "branch", alert{RequestID: "new-zero"}))
	result, err := f.db.Exec(`INSERT INTO billing_alert(station,request_id,created_at,snapshot) VALUES('branch','old-zero',100,'{"request_id":"old-zero","quota":0}')`)
	require.NoError(t, err)
	zeroID, err := result.LastInsertId()
	require.NoError(t, err)
	require.NoError(t, f.ingest(ctx, "branch", alert{RequestID: "review", Quota: 20}))
	var reviewID int64
	require.NoError(t, f.db.QueryRow(`SELECT id FROM billing_alert WHERE request_id='review'`).Scan(&reviewID))
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM billing_alert`).Scan(&count))
	assert.Equal(t, 2, count)
	request := func(method, suffix string, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/f/billingalert/api/records"+suffix, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		return w
	}
	pending := request("GET", "?station=branch", "")
	assert.NotContains(t, pending.Body.String(), "old-zero")
	assert.Contains(t, pending.Body.String(), "review")
	assert.Equal(t, 404, request("POST", fmt.Sprintf("/%d/resolve?station=branch", zeroID), `{"method":"upstream"}`).Code)
	path := fmt.Sprintf("/%d/resolve?station=branch", reviewID)
	closed := request("POST", path, `{"method":"dismiss"}`)
	require.Equal(t, 200, closed.Code, closed.Body.String())
	assert.JSONEq(t, `{"outcome":"dismissed"}`, closed.Body.String())
	assert.Equal(t, 409, request("POST", path, `{"method":"dismiss"}`).Code)
	assert.Equal(t, 409, request("POST", path, `{"method":"upstream"}`).Code)
	assert.Zero(t, calls.Load())
	assert.JSONEq(t, `{"items":[],"next":0}`, request("GET", "?station=branch", "").Body.String())
	history := request("GET", "?station=branch&tab=history", "").Body.String()
	assert.Contains(t, history, `"actor":"operator","method":"dismiss"`)
	assert.Contains(t, history, `"outcome":"dismissed"`)
	assert.Equal(t, 1, strings.Count(history, `"outcome":"dismissed"`))
	notifier := &testNotice{}
	f.deps.BillingAlertNotify = notifier
	require.NoError(t, f.push(ctx, "branch", "业务站"))
	assert.Empty(t, notifier.messages)
}

func TestResolutionRejectsMainAndPreservesPendingProjection(t *testing.T) {
	var calls []string
	f, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		assert.Equal(t, "Bearer branch", r.Header.Get("Authorization"))
		if len(calls) == 1 {
			var body upstream.BillingAdjustment
			if assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
				assert.Equal(t, "req-1", body.RequestID)
				assert.Equal(t, "0", body.Amount)
				assert.Equal(t, new(int64), body.Input)
				assert.Equal(t, new(int64), body.Cache)
			}
			fmt.Fprint(w, `{"success":true,"data":{"status":"applied_log_pending","financial_applied":true,"receipt":{"id":9,"request_id":"req-1","old_quota":100,"new_quota":0,"log_updated":false}}}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"financial_applied":true,"already_applied":true,"original_tokens":{"input_tokens":20,"cache_tokens":3,"output_tokens":0},"corrected_tokens":{"input_tokens":0,"cache_tokens":0,"output_tokens":0},"receipt":{"id":9,"request_id":"req-1","old_quota":100,"new_quota":0,"log_updated":true}}}`)
	}))
	require.NoError(t, f.ingest(context.Background(), "branch", alert{RequestID: "req-1", Quota: 100}))
	post := func(station, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/f/billingalert/api/records/1/resolve?station="+station, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	manual := `{"method":"manual","request_id":"ignored","amount_usd":"0","input_tokens":0,"cache_tokens":0}`
	assert.Equal(t, 400, post("main", manual).Code)
	assert.Equal(t, 400, post("branch", `{"method":"manual","amount_usd":"0","input_tokens":0}`).Code)
	assert.Empty(t, calls)
	first := post("branch", manual)
	require.Equal(t, 200, first.Code, first.Body.String())
	assert.Contains(t, first.Body.String(), `"outcome":"log_pending"`)
	second := post("branch", `{"method":"upstream"}`)
	require.Equal(t, 200, second.Code, second.Body.String())
	assert.Equal(t, 409, post("branch", manual).Code)
	assert.Equal(t, []string{"/api/log/usage_adjustment", "/api/log/usage_backfill/reconcile"}, calls)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/f/billingalert/api/records?station=branch&tab=history", nil))
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), `"actor":"operator"`)
	assert.Contains(t, w.Body.String(), `"original_tokens":{"input_tokens":20,"cache_tokens":3,"cache_creation_tokens":0,"output_tokens":0}`)
	assert.Contains(t, w.Body.String(), `"corrected_tokens":{"input_tokens":0,"cache_tokens":0,"cache_creation_tokens":0,"output_tokens":0}`)
}

func TestResolutionReportsUpstreamStreamAbnormal(t *testing.T) {
	f, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"success":false,"reason":"upstream_stream_abnormal","message":"upstream details"}`)
	}))
	require.NoError(t, f.ingest(context.Background(), "branch", alert{RequestID: "req-1", Quota: 100}))
	req := httptest.NewRequest("POST", "/f/billingalert/api/records/1/resolve?station=branch", strings.NewReader(`{"method":"upstream"}`))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	assert.Equal(t, http.StatusBadGateway, response.Code)
	assert.Contains(t, response.Body.String(), "上游日志记录了流异常，未调账")
	assert.NotContains(t, response.Body.String(), "upstream details")
	history := httptest.NewRecorder()
	mux.ServeHTTP(history, httptest.NewRequest("GET", "/f/billingalert/api/records?station=branch&tab=history", nil))
	assert.Equal(t, http.StatusOK, history.Code)
	assert.Contains(t, history.Body.String(), "上游日志记录了流异常，未调账")
}

func TestPollAndManualAdjustIncludesCacheCreationAndOutputTokens(t *testing.T) {
	var adjusted upstream.BillingAdjustment
	f, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/log/usage_backfill/failed":
			fmt.Fprint(w, `{"success":true,"data":{"items":[`+
				`{"request_id":"req-cc-split","created_at":1001,"model_name":"claude","quota":500,"prompt_tokens":10,"completion_tokens":20,"usage_backfill_status":"warning","other":"{\"cache_tokens\":5,\"cache_creation_tokens_5m\":30,\"cache_creation_tokens_1h\":20}"},`+
				`{"request_id":"req-cc-plain","created_at":1002,"model_name":"claude","quota":300,"prompt_tokens":8,"completion_tokens":12,"usage_backfill_status":"warning","other":"{\"cache_tokens\":2,\"cache_creation_tokens\":15}"}`+
				`],"has_more":false}}`)
		case "/api/log/usage_adjustment":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&adjusted))
			fmt.Fprint(w, `{"success":true,"data":{"status":"applied","financial_applied":true,"original_tokens":{"input_tokens":10,"cache_tokens":5,"cache_creation_tokens":50,"output_tokens":20},"corrected_tokens":{"input_tokens":11,"cache_tokens":6,"cache_creation_tokens":88,"output_tokens":0},"receipt":{"id":12,"request_id":"req-cc-split","old_quota":500,"new_quota":600,"log_updated":true}}}`)
		default:
			t.Fatalf("unexpected upstream call: %s", r.URL.Path)
		}
	}))

	require.NoError(t, f.poll(context.Background(), "branch", 1000))

	pendingResp := httptest.NewRecorder()
	mux.ServeHTTP(pendingResp, httptest.NewRequest("GET", "/f/billingalert/api/records?station=branch&tab=pending", nil))
	require.Equal(t, http.StatusOK, pendingResp.Code)
	assert.Contains(t, pendingResp.Body.String(), `"request_id":"req-cc-split"`)
	assert.Contains(t, pendingResp.Body.String(), `"cache_creation":50`)
	assert.Contains(t, pendingResp.Body.String(), `"cache_creation":15`)

	var list struct {
		Items []struct {
			ID        int64  `json:"id"`
			RequestID string `json:"request_id"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(pendingResp.Body.Bytes(), &list))
	var splitID int64
	for _, item := range list.Items {
		if item.RequestID == "req-cc-split" {
			splitID = item.ID
		}
	}
	require.NotZero(t, splitID)

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", fmt.Sprintf("/f/billingalert/api/records/%d/resolve?station=branch", splitID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	assert.Equal(t, http.StatusBadRequest, post(`{"method":"manual","amount_usd":"0.12","input_tokens":11,"cache_tokens":6,"cache_creation_tokens":-5}`).Code)
	assert.Equal(t, http.StatusBadRequest, post(`{"method":"manual","amount_usd":"0.12","input_tokens":11,"cache_tokens":6,"output_tokens":-1}`).Code)

	okResp := post(`{"method":"manual","amount_usd":"0.12","input_tokens":11,"cache_tokens":6,"cache_creation_tokens":88,"output_tokens":0}`)
	require.Equal(t, http.StatusOK, okResp.Code, okResp.Body.String())
	require.NotNil(t, adjusted.CacheCreation)
	assert.EqualValues(t, 88, *adjusted.CacheCreation)
	require.NotNil(t, adjusted.Output)
	assert.Zero(t, *adjusted.Output)

	histResp := httptest.NewRecorder()
	mux.ServeHTTP(histResp, httptest.NewRequest("GET", "/f/billingalert/api/records?station=branch&tab=history", nil))
	require.Equal(t, http.StatusOK, histResp.Code)
	assert.Contains(t, histResp.Body.String(), `"cache_creation_tokens":88`)
	assert.Contains(t, histResp.Body.String(), `"cache_creation_tokens":50`)
	assert.Contains(t, histResp.Body.String(), `"output_tokens":20`)
	assert.Contains(t, histResp.Body.String(), `"output_tokens":0`)
}

func TestMountRedirectsPageToApp(t *testing.T) {
	_, mux := billingFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/f/billingalert/", "/app/#%2Ff%2Fbillingalert%2F"},
		{"/f/billingalert/?station=branch", "/app/#%2Ff%2Fbillingalert%2F%3Fstation=branch"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}
}

func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(testRouter{mux}, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})
	assert.Empty(t, f.Jobs())

	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/f/billingalert/", nil))
	require.Equal(t, http.StatusFound, page.Code)
	assert.Equal(t, "/app/#%2Ff%2Fbillingalert%2F", page.Header().Get("Location"))

	apiGet := httptest.NewRecorder()
	mux.ServeHTTP(apiGet, httptest.NewRequest(http.MethodGet, "/f/billingalert/api/stations", nil))
	assert.Equal(t, http.StatusServiceUnavailable, apiGet.Code)
	assert.Contains(t, apiGet.Body.String(), "预警数据库不可用")

	apiPost := httptest.NewRecorder()
	mux.ServeHTTP(apiPost, httptest.NewRequest(http.MethodPost, "/f/billingalert/api/records/1/resolve", nil))
	assert.Equal(t, http.StatusServiceUnavailable, apiPost.Code)
	assert.Contains(t, apiPost.Body.String(), "预警数据库不可用")
}
