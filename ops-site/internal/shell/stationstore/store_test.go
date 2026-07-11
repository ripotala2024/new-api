package stationstore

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
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestStore_UpsertGetRoundTrip(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "国内主站", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1, IsDefault: true}))
	got, ok, err := s.Get("cn")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-cn", got.SK) // 解密还原
	assert.True(t, got.IsDefault)
}

func TestStore_DefaultIsExclusive(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk-a", UID: 1, IsDefault: true}))
	require.NoError(t, s.Upsert(Record{ID: "us", Name: "B", BaseURL: "u", SK: "sk-b", UID: 1, IsDefault: true}))
	list, err := s.List()
	require.NoError(t, err)
	defaults := 0
	for _, r := range list {
		if r.IsDefault {
			defaults++
		}
	}
	assert.Equal(t, 1, defaults) // 只剩最后设置的默认站
}

func TestStore_UpsertEmptySKKeepsOld(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk-old", UID: 1}))
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A2", BaseURL: "u2", SK: "", UID: 2}))
	got, _, err := s.Get("cn")
	require.NoError(t, err)
	assert.Equal(t, "sk-old", got.SK) // SK 留空 => 保留原令牌
	assert.Equal(t, "A2", got.Name)   // 其他字段更新
}

func TestStore_Delete(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk", UID: 1}))
	existed, err := s.Delete("cn")
	require.NoError(t, err)
	assert.True(t, existed) // 命中并删除
	_, ok, err := s.Get("cn")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestStore_DeleteMissingReturnsFalse(t *testing.T) {
	s := newTestStore(t)
	existed, err := s.Delete("nope")
	require.NoError(t, err)
	assert.False(t, existed) // 不存在 => false，无错误
}
