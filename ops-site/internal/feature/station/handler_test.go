package station

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskSK(t *testing.T) {
	assert.Equal(t, "sk-••••••9e01", maskSK("sk-abcdef9e01"))
	assert.Equal(t, "••••", maskSK("xy"))
}

func TestHandler_ListMasksSK(t *testing.T) {
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: "u", SK: "sk-abcdef9e01", UID: 1}))
	h := newHandler(st, station.New(nil, ""), http.DefaultClient)

	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/stations", nil))
	body := rec.Body.String()
	assert.Contains(t, body, "sk-••••••9e01")
	assert.NotContains(t, body, "sk-abcdef9e01") // 明文绝不出现
}

func TestHandler_UpsertReloadsRegistry(t *testing.T) {
	st := newMemStore(t)
	reg := station.New(nil, "")
	h := newHandler(st, reg, http.DefaultClient)

	req := httptest.NewRequest(http.MethodPost, "/api/stations",
		strings.NewReader(`{"id":"cn","name":"国内","base_url":"https://cn.x","uid":1,"sk":"sk-cn","is_default":true}`))
	rec := httptest.NewRecorder()
	h.Upsert(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	got, ok := reg.Get("cn") // registry 已热重载
	require.True(t, ok)
	assert.Equal(t, "https://cn.x", got.BaseURL)
	assert.Equal(t, "sk-cn", got.SK)
}

func TestHandler_TestConnection(t *testing.T) {
	var authz, uid string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authz, uid = r.Header.Get("Authorization"), r.Header.Get("New-Api-User")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id","name","status"],"rows":[]}}`))
	}))
	defer up.Close()

	st := newMemStore(t)
	h := newHandler(st, station.New(nil, ""), up.Client())
	body := `{"base_url":"` + up.URL + `","uid":9,"sk":"sk-probe"}`
	rec := httptest.NewRecorder()
	h.Test(rec, httptest.NewRequest(http.MethodPost, "/api/test", strings.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Bearer sk-probe", authz)
	assert.Equal(t, "9", uid)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["ok"])
	assert.NotNil(t, got["latency_ms"])
}

func TestHandler_DeleteReloadsRegistry(t *testing.T) {
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: "u", SK: "sk", UID: 1}))
	reg := station.New([]station.Station{{ID: "cn"}}, "cn")
	h := newHandler(st, reg, http.DefaultClient)
	rec := httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, "/api/stations?id=cn", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	_, ok := reg.Get("cn")
	assert.False(t, ok)
}

func TestHandler_DeleteMissingReturns404(t *testing.T) {
	st := newMemStore(t)
	h := newHandler(st, station.New(nil, ""), http.DefaultClient)
	rec := httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, "/api/stations?id=ghost", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// optionState 是 fakeOptionServer 的可读回内存态：总开关 + 白名单原始值。
type optionState struct {
	enabled   func() bool
	whitelist func() string
}

// fakeOptionServer 模拟主站 /api/option/：GET 回当前配置，PUT 改内存值（含白名单）。
func fakeOptionServer(t *testing.T, enabled bool, whitelist string) (*httptest.Server, optionState) {
	t.Helper()
	curEnabled := enabled
	curWL := whitelist
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			en := "false"
			if curEnabled {
				en = "true"
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[` +
				`{"key":"SqlExecEnabled","value":"` + en + `"},` +
				`{"key":"SqlExecGlobalAllowedIPs","value":"` + curWL + `"}]}`))
		case http.MethodPut:
			var body struct {
				Key   string `json:"key"`
				Value any    `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body.Key {
			case "SqlExecEnabled":
				curEnabled = body.Value == true || body.Value == "true"
			case "SqlExecGlobalAllowedIPs":
				if s, ok := body.Value.(string); ok {
					curWL = s
				}
			}
			_, _ = w.Write([]byte(`{"success":true,"data":""}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, optionState{
		enabled:   func() bool { return curEnabled },
		whitelist: func() string { return curWL },
	}
}

func TestHandler_SqlExecStatus(t *testing.T) {
	srv, _ := fakeOptionServer(t, true, "10.0.0.0/8")
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: srv.URL, SK: "sk", UID: 1}))
	h := newHandler(st, station.New(nil, ""), srv.Client())

	rec := httptest.NewRecorder()
	h.SqlExecStatus(rec, httptest.NewRequest(http.MethodGet, "/api/sql-exec?id=cn", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["available"])
	assert.Equal(t, true, got["enabled"])
	assert.Equal(t, false, got["whitelist_empty"])
	assert.Equal(t, "10.0.0.0/8", got["whitelist"]) // 原始值回显供编辑
}

func TestHandler_SqlExecStatus_WhitelistEmpty(t *testing.T) {
	srv, _ := fakeOptionServer(t, true, "")
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: srv.URL, SK: "sk", UID: 1}))
	h := newHandler(st, station.New(nil, ""), srv.Client())

	rec := httptest.NewRecorder()
	h.SqlExecStatus(rec, httptest.NewRequest(http.MethodGet, "/api/sql-exec?id=cn", nil))
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["enabled"])
	assert.Equal(t, true, got["whitelist_empty"]) // 白名单空 → UI 会提示
}

func TestHandler_SqlExecToggle(t *testing.T) {
	srv, state := fakeOptionServer(t, false, "10.0.0.0/8")
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: srv.URL, SK: "sk", UID: 1}))
	h := newHandler(st, station.New(nil, ""), srv.Client())

	rec := httptest.NewRecorder()
	h.SqlExecToggle(rec, httptest.NewRequest(http.MethodPost, "/api/sql-exec",
		strings.NewReader(`{"id":"cn","enabled":true}`)))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, true, got["enabled"])
	assert.True(t, state.enabled(), "主站开关应已被置为 true")
}

func TestHandler_SqlExecWhitelist(t *testing.T) {
	srv, state := fakeOptionServer(t, true, "")
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: srv.URL, SK: "sk", UID: 1}))
	h := newHandler(st, station.New(nil, ""), srv.Client())

	rec := httptest.NewRecorder()
	// 故意带空格与空项，验证 normalizeCSVList 规整。
	h.SqlExecWhitelist(rec, httptest.NewRequest(http.MethodPost, "/api/sql-exec/whitelist",
		strings.NewReader(`{"id":"cn","whitelist":" 127.0.0.1 , ::1 , ,10.0.0.0/8 "}`)))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, false, got["whitelist_empty"])
	// 规整后应无空格无空项
	assert.Equal(t, "127.0.0.1,::1,10.0.0.0/8", got["whitelist"])
	assert.Equal(t, "127.0.0.1,::1,10.0.0.0/8", state.whitelist(), "主站白名单应已写入规整值")
}

func TestHandler_SqlExecWhitelist_Clear(t *testing.T) {
	srv, state := fakeOptionServer(t, true, "10.0.0.0/8")
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: srv.URL, SK: "sk", UID: 1}))
	h := newHandler(st, station.New(nil, ""), srv.Client())

	rec := httptest.NewRecorder()
	h.SqlExecWhitelist(rec, httptest.NewRequest(http.MethodPost, "/api/sql-exec/whitelist",
		strings.NewReader(`{"id":"cn","whitelist":"  "}`)))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, true, got["whitelist_empty"]) // 清空后为空
	assert.Equal(t, "", state.whitelist())
}

func TestHandler_SqlExecStatus_StationNotFound(t *testing.T) {
	st := newMemStore(t)
	h := newHandler(st, station.New(nil, ""), http.DefaultClient)
	rec := httptest.NewRecorder()
	h.SqlExecStatus(rec, httptest.NewRequest(http.MethodGet, "/api/sql-exec?id=ghost", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func newMemStore(t *testing.T) *stationstore.Store {
	t.Helper()
	db := openMemDB(t)
	s, err := stationstore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func openMemDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range stationstore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	return db
}
