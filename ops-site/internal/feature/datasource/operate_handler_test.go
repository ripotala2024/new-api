package datasource

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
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
