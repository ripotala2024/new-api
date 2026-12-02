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
	require.NoError(t, ApplyMigrations(db))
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

func TestOperateMonitorSwitches_DefaultAndUpdate(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "m1", Name: "M1", BaseURL: "u", SK: "sk", UID: 1, IsMain: true}))
	got, ok, err := s.GetOperate("m1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, got.LatmonDisabled)
	assert.False(t, got.ErrmonDisabled)

	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "m1", Name: "M1", BaseURL: "u", UID: 1, IsMain: true,
		LatmonDisabled: true, ErrmonDisabled: true,
	}))
	got, ok, err = s.GetOperate("m1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, got.LatmonDisabled)
	assert.True(t, got.ErrmonDisabled)

	list, err := s.ListOperate()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].LatmonDisabled)
	assert.True(t, list[0].ErrmonDisabled)
}

func TestListIPNotes_Empty(t *testing.T) {
	s := newTestStore(t)
	notes, err := s.ListIPNotes("station-1")
	require.NoError(t, err)
	assert.Empty(t, notes) // 无行时返回空 map（非 nil）
}

func TestReplaceIPNotes_InsertAndReplace(t *testing.T) {
	s := newTestStore(t)

	// 首次插入两条备注
	require.NoError(t, s.ReplaceIPNotes("station-1", []IPNote{
		{IP: "10.0.0.1", Note: "主控节点"},
		{IP: "10.0.0.2", Note: "备控节点"},
	}))

	list, err := s.ListIPNotes("station-1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"10.0.0.1": "主控节点",
		"10.0.0.2": "备控节点",
	}, list)

	// 替换：新增一条，删除一条（通过 note 为空），保留一条
	require.NoError(t, s.ReplaceIPNotes("station-1", []IPNote{
		{IP: "10.0.0.2", Note: "改名：新备控"},
		{IP: "10.0.0.3", Note: "新节点"},
		// 10.0.0.1 不在新集合中，会被完全删除
	}))

	list, err = s.ListIPNotes("station-1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"10.0.0.2": "改名：新备控",
		"10.0.0.3": "新节点",
	}, list)
}

func TestReplaceIPNotes_SkipsEmptyNote(t *testing.T) {
	s := newTestStore(t)

	// note 为空的行不入库
	require.NoError(t, s.ReplaceIPNotes("station-1", []IPNote{
		{IP: "10.0.0.1", Note: "入库"},
		{IP: "10.0.0.2", Note: ""}, // 跳过
		{IP: "", Note: "入库"},     // 跳过（IP 为空）
	}))

	list, err := s.ListIPNotes("station-1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"10.0.0.1": "入库",
	}, list)
}

func TestReplaceIPNotes_IsolatedPerStation(t *testing.T) {
	s := newTestStore(t)

	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{
		{IP: "10.0.0.1", Note: "cn 主控"},
	}))
	require.NoError(t, s.ReplaceIPNotes("us", []IPNote{
		{IP: "10.0.0.1", Note: "us 主控"},
	}))

	cn, err := s.ListIPNotes("cn")
	require.NoError(t, err)
	assert.Equal(t, "cn 主控", cn["10.0.0.1"])

	us, err := s.ListIPNotes("us")
	require.NoError(t, err)
	assert.Equal(t, "us 主控", us["10.0.0.1"])

	// 替换 cn，us 不受影响
	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{
		{IP: "10.0.0.2", Note: "新 IP"},
	}))

	cn, err = s.ListIPNotes("cn")
	require.NoError(t, err)
	assert.NotContains(t, cn, "10.0.0.1")
	assert.Equal(t, "新 IP", cn["10.0.0.2"])

	us, err = s.ListIPNotes("us")
	require.NoError(t, err)
	assert.Equal(t, "us 主控", us["10.0.0.1"]) // 未变
}


func TestLinkedCategoryFilter(t *testing.T) {
	s := newTestStore(t)

	_, err := s.CreateLinked(LinkedSite{Name: "关联A", URL: "https://a.example", Category: "linked"})
	require.NoError(t, err)
	opsID, err := s.CreateLinked(LinkedSite{Name: "运维B", URL: "https://b.example", Category: "ops"})
	require.NoError(t, err)

	linked, err := s.ListLinked("linked")
	require.NoError(t, err)
	assert.Len(t, linked, 1)
	assert.Equal(t, "关联A", linked[0].Name)

	ops, err := s.ListLinked("ops")
	require.NoError(t, err)
	assert.Len(t, ops, 1)
	assert.Equal(t, "运维B", ops[0].Name)

	// GetLinked 按全局 id，与 category 无关。
	got, ok, err := s.GetLinked(opsID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "ops", got.Category)
}

func TestLinkedCategoryDefaultBackfill(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	// 模拟存量行：不显式写 category，由 ADD COLUMN DEFAULT 'linked' 兜底。
	_, err = db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,updated_at) VALUES ('旧','https://old.example','','',0,1,0)`)
	require.NoError(t, err)
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	linked, err := s.ListLinked("linked")
	require.NoError(t, err)
	assert.Len(t, linked, 1)
	assert.Equal(t, "linked", linked[0].Category)
}

func TestOperateAnalyticsConfigRoundTripAndClear(t *testing.T) {
	s := newTestStore(t)
	secret := "0123456789abcdef0123456789abcdef"

	// 1. 新增带分析站 URL + SK
	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "s1", Name: "业务站", BaseURL: "https://api.example.com", UID: 1, SK: "sk-main",
		AnalyticsURL: "https://analytics.example.com", AnalyticsSK: secret,
	}))
	got, ok, err := s.GetOperate("s1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "https://analytics.example.com", got.AnalyticsURL)
	assert.Equal(t, secret, got.AnalyticsSK)

	// 2. 更新时不传 AnalyticsSK，原分析站密文保留
	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "s1", Name: "业务站-改", BaseURL: "https://api.example.com", UID: 1,
		AnalyticsURL: "https://analytics.example.com",
	}))
	got, ok, err = s.GetOperate("s1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "业务站-改", got.Name)
	assert.Equal(t, secret, got.AnalyticsSK)

	// 3. 显式清空分析站 SK 后，读取成功且为空
	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "s1", Name: "业务站-改", BaseURL: "https://api.example.com", UID: 1,
		AnalyticsURL: "", ClearAnalyticsSK: true,
	}))
	got, ok, err = s.GetOperate("s1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Empty(t, got.AnalyticsURL)
	assert.Empty(t, got.AnalyticsSK)

	list, err := s.ListOperate()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Empty(t, list[0].AnalyticsSK)
}
