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
	for _, ddl := range datasourcestore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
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
