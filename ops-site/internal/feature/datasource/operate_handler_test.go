package datasource

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// newDSStore 构造一个内存 SQLite 支撑的 datasourcestore.Store，供本包各测试复用。
func newDSStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	require.NoError(t, err)
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestOperateListMasksSK(t *testing.T) {
	store := newDSStore(t)
	require.NoError(t, store.UpsertOperate(datasourcestore.OperateRecord{ID: "m", Name: "n", BaseURL: "u", UID: 1, SK: "sk-abcdef"}))
	oh := &operateHandler{store: store}
	req := httptest.NewRequest(http.MethodGet, "/api/operate/stations", nil)
	rec := httptest.NewRecorder()
	oh.List(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "sk-abcdef") // 明文 SK 不外泄
}

func TestSplitWhitelistIPs_OrderDedupTrim(t *testing.T) {
	assert.Equal(t, []string{"1.1.1.1", "2.2.2.0/24"},
		splitWhitelistIPs(" 1.1.1.1 , 2.2.2.0/24 ,1.1.1.1, "))
	assert.Empty(t, splitWhitelistIPs(""))
	assert.Empty(t, splitWhitelistIPs("  ,  "))
}

func TestSqlExecEntriesJoin(t *testing.T) {
	store := newDSStore(t)
	require.NoError(t, store.ReplaceIPNotes("cn", []datasourcestore.IPNote{
		{IP: "1.1.1.1", Note: "办公室"},
		{IP: "9.9.9.9", Note: "孤儿"}, // 主站已无 => 不应出现在 entries
	}))
	// 模拟读路径 join：主站串 = 1.1.1.1,2.2.2.2（2.2.2.2 主站有本地无备注）
	notes, err := store.ListIPNotes("cn")
	require.NoError(t, err)
	ips := splitWhitelistIPs("1.1.1.1,2.2.2.2")
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": notes[ip]})
	}
	assert.Equal(t, []map[string]any{
		{"ip": "1.1.1.1", "note": "办公室"},
		{"ip": "2.2.2.2", "note": ""},
	}, entries)
}

func TestEntriesToCSVAndNotes(t *testing.T) {
	csv, notes := entriesToCSVAndNotes([]wlEntry{
		{IP: " 1.1.1.1 ", Note: " 办公室 "},
		{IP: "2.2.2.0/24", Note: ""},
		{IP: "1.1.1.1", Note: "重复应丢"}, // 去重：保留首次
		{IP: "  ", Note: "空IP丢"},        // 空 IP 整条丢
	})
	assert.Equal(t, "1.1.1.1,2.2.2.0/24", csv)
	assert.Equal(t, []datasourcestore.IPNote{
		{IP: "1.1.1.1", Note: "办公室"},
		{IP: "2.2.2.0/24", Note: ""},
	}, notes)
}

func TestEntriesToCSVAndNotes_Empty(t *testing.T) {
	csv, notes := entriesToCSVAndNotes(nil)
	assert.Equal(t, "", csv)
	assert.Empty(t, notes)
}

func TestOperateUpsert_MonitorSwitchesReloadAndPreserve(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ds.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	store, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	reg := station.New(nil, "")
	oh := newOperateHandler(store, reg, nil)

	// 1. 新增未传监控开关 => 默认开启
	req := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"m1","name":"主站","base_url":"https://a.example.com","uid":1,"sk":"sk-1","is_main":true}`))
	rec := httptest.NewRecorder()
	oh.Upsert(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	st, ok := reg.Get("m1")
	require.True(t, ok)
	assert.True(t, st.LatmonEnabled())
	assert.True(t, st.ErrmonEnabled())

	// 2. 显式关闭延迟预警
	req2 := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"m1","name":"主站","base_url":"https://a.example.com","uid":1,"is_main":true,"latmon_enabled":false}`))
	rec2 := httptest.NewRecorder()
	oh.Upsert(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)

	st, ok = reg.Get("m1")
	require.True(t, ok)
	assert.False(t, st.LatmonEnabled())
	assert.True(t, st.ErrmonEnabled())

	// 3. 更新时不传开关字段 => 沿用原值（不意外重开）
	req3 := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"m1","name":"主站改名","base_url":"https://a.example.com","uid":1,"is_main":true}`))
	rec3 := httptest.NewRecorder()
	oh.Upsert(rec3, req3)
	require.Equal(t, http.StatusOK, rec3.Code)

	st, ok = reg.Get("m1")
	require.True(t, ok)
	assert.False(t, st.LatmonEnabled())

	// 4. List 返回 latmon_enabled / errmon_enabled
	listReq := httptest.NewRequest(http.MethodGet, "/api/operate/stations", nil)
	listRec := httptest.NewRecorder()
	oh.List(listRec, listReq)
	require.Equal(t, http.StatusOK, listRec.Code)
	var body struct {
		Stations []stationView `json:"stations"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &body))
	require.Len(t, body.Stations, 1)
	assert.False(t, body.Stations[0].LatmonEnabled)
	assert.True(t, body.Stations[0].ErrmonEnabled)
}

func TestOperateAnalyticsConfig_ValidateMaskPreserveAndClear(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ds.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	store, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	reg := station.New(nil, "")
	oh := newOperateHandler(store, reg, nil)
	validSecret := "analytics-secret-0123456789abcdef-9999"

	// 1. 非法分析站 URL（非 https / 带路径）被拒
	for _, badURL := range []string{"http://analytics.example.com", "https://analytics.example.com/path"} {
		req := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
			bytes.NewBufferString(`{"id":"s1","name":"站点1","base_url":"https://a.example.com","uid":1,"sk":"sk-1","analytics_url":"`+badURL+`"}`))
		rec := httptest.NewRecorder()
		oh.Upsert(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "url=%s", badURL)
	}

	// 2. 短分析站 SK（<32 字节）被拒
	shortReq := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"s1","name":"站点1","base_url":"https://a.example.com","uid":1,"sk":"sk-1","analytics_sk":"too-short"}`))
	shortRec := httptest.NewRecorder()
	oh.Upsert(shortRec, shortReq)
	assert.Equal(t, http.StatusBadRequest, shortRec.Code)

	// 3. 合法配置保存并热重载到 registry（末尾斜杠自动规范化）
	okReq := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"s1","name":"站点1","base_url":"https://a.example.com","uid":1,"sk":"sk-1","analytics_url":"https://an.example.com/","analytics_sk":"`+validSecret+`"}`))
	okRec := httptest.NewRecorder()
	oh.Upsert(okRec, okReq)
	require.Equal(t, http.StatusOK, okRec.Code)

	st, ok := reg.Get("s1")
	require.True(t, ok)
	assert.Equal(t, "https://an.example.com", st.AnalyticsURL)
	assert.Equal(t, validSecret, st.AnalyticsSK)
	assert.True(t, st.HasAnalytics())

	// 4. List 返回脱敏结果，不泄露明文分析站 SK
	listRec := httptest.NewRecorder()
	oh.List(listRec, httptest.NewRequest(http.MethodGet, "/api/operate/stations", nil))
	require.Equal(t, http.StatusOK, listRec.Code)
	assert.NotContains(t, listRec.Body.String(), validSecret)
	var listBody struct {
		Stations []stationView `json:"stations"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listBody))
	require.Len(t, listBody.Stations, 1)
	assert.Equal(t, "https://an.example.com", listBody.Stations[0].AnalyticsURL)
	assert.True(t, listBody.Stations[0].HasAnalyticsSK)
	assert.Equal(t, "••••••9999", listBody.Stations[0].AnalyticsSKMasked)

	// 5. 局部更新不传 analytics_url/analytics_sk 时，原有配置保持不变
	patchReq := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"s1","name":"站点1-新","base_url":"https://a.example.com","uid":1,"errmon_enabled":false}`))
	patchRec := httptest.NewRecorder()
	oh.Upsert(patchRec, patchReq)
	require.Equal(t, http.StatusOK, patchRec.Code)
	st, _ = reg.Get("s1")
	assert.Equal(t, "https://an.example.com", st.AnalyticsURL)
	assert.Equal(t, validSecret, st.AnalyticsSK)

	// 6. 显式清空分析站配置
	clearReq := httptest.NewRequest(http.MethodPost, "/api/operate/stations",
		bytes.NewBufferString(`{"id":"s1","name":"站点1-新","base_url":"https://a.example.com","uid":1,"analytics_url":"","clear_analytics_sk":true}`))
	clearRec := httptest.NewRecorder()
	oh.Upsert(clearRec, clearReq)
	require.Equal(t, http.StatusOK, clearRec.Code)
	st, _ = reg.Get("s1")
	assert.Empty(t, st.AnalyticsURL)
	assert.Empty(t, st.AnalyticsSK)
	assert.False(t, st.HasAnalytics())
}
