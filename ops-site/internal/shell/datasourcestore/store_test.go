package datasourcestore

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestOperateCRUDRoundTrip(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "main", Name: "主站", BaseURL: "https://a.com", UID: 1, SK: "sk-secret", IsDefault: true, Sort: 0,
	}))
	got, ok, err := s.GetOperate("main")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-secret", got.SK) // 解密后等于原值
	assert.True(t, got.IsDefault)
}

func TestUpsertOperateEmptySKKeepsOriginal(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "m", Name: "n", BaseURL: "u", UID: 1, SK: "keep"}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "m", Name: "n2", BaseURL: "u", UID: 1, SK: ""}))
	got, _, err := s.GetOperate("m")
	require.NoError(t, err)
	assert.Equal(t, "keep", got.SK)
	assert.Equal(t, "n2", got.Name)
}
