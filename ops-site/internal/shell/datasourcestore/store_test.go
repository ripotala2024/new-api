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
	t.Cleanup(func() { _ = db.Close() })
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

func TestUpsertOperate_DefaultIsExclusive(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "cn", Name: "A", BaseURL: "u", SK: "sk-a", UID: 1, IsDefault: true}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "us", Name: "B", BaseURL: "u", SK: "sk-b", UID: 1, IsDefault: true}))

	list, err := s.ListOperate()
	require.NoError(t, err)
	defaults := 0
	for _, r := range list {
		if r.IsDefault {
			defaults++
		}
	}
	assert.Equal(t, 1, defaults) // 只剩最后设置的默认站

	cn, ok, err := s.GetOperate("cn")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, cn.IsDefault) // 第一条被清为 false

	us, ok, err := s.GetOperate("us")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, us.IsDefault)
}

func TestDeleteOperate(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "cn", Name: "A", BaseURL: "u", SK: "sk", UID: 1}))

	existed, err := s.DeleteOperate("cn")
	require.NoError(t, err)
	assert.True(t, existed) // 命中并删除

	_, ok, err := s.GetOperate("cn")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestDeleteOperate_MissingReturnsFalse(t *testing.T) {
	s := newTestStore(t)
	existed, err := s.DeleteOperate("nope")
	require.NoError(t, err)
	assert.False(t, existed) // 不存在 => false，无错误
}

func TestListOperate_OrderedBySortThenID(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "c", Name: "C", BaseURL: "u", SK: "sk-c", UID: 1, Sort: 2}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "a", Name: "A", BaseURL: "u", SK: "sk-a", UID: 1, Sort: 0}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "b", Name: "B", BaseURL: "u", SK: "sk-b", UID: 1, Sort: 1}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "d", Name: "D", BaseURL: "u", SK: "sk-d", UID: 1, Sort: 2}))

	list, err := s.ListOperate()
	require.NoError(t, err)
	require.Len(t, list, 4)

	var ids []string
	for _, r := range list {
		ids = append(ids, r.ID)
	}
	// sort 升序；sort 相同时按 id 升序（c、d 同 sort=2，按 id 排 c 在前）
	assert.Equal(t, []string{"a", "b", "c", "d"}, ids)
}
