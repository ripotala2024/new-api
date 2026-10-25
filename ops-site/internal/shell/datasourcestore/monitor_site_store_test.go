package datasourcestore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonitorSiteCRUDRoundTrip(t *testing.T) {
	s := newTestStore(t)

	id, err := s.CreateMonitorSite(MonitorSite{
		Name: "模型智力", URL: "https://cctest.example.com", Note: "外部测评站", Sort: 10, Enabled: true,
	})
	require.NoError(t, err)
	require.NotZero(t, id)

	got, found, err := s.GetMonitorSite(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "模型智力", got.Name)
	assert.Equal(t, "https://cctest.example.com", got.URL)
	assert.Equal(t, "外部测评站", got.Note)
	assert.Equal(t, 10, got.Sort)
	assert.True(t, got.Enabled)

	got.Name, got.Enabled, got.Sort = "智力·外部", false, 5
	ok, err := s.UpdateMonitorSite(got)
	require.NoError(t, err)
	require.True(t, ok)

	after, found, err := s.GetMonitorSite(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "智力·外部", after.Name)
	assert.False(t, after.Enabled, "下线状态必须落库——移动端靠它决定是否出分段")
	assert.Equal(t, 5, after.Sort)

	require.NoError(t, s.DeleteMonitorSite(id))
	_, found, err = s.GetMonitorSite(id)
	require.NoError(t, err)
	assert.False(t, found)
}

// 分段条顺序完全由 sort 决定（UI 不再做二次排序），故列表顺序是对外契约。
func TestListMonitorSitesOrderedBySortThenID(t *testing.T) {
	s := newTestStore(t)
	for _, spec := range []struct {
		name string
		sort int
	}{{"丙", 30}, {"甲", 10}, {"乙同序A", 20}, {"乙同序B", 20}} {
		_, err := s.CreateMonitorSite(MonitorSite{Name: spec.name, URL: "http://10.0.0.1", Sort: spec.sort, Enabled: true})
		require.NoError(t, err)
	}
	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	names := make([]string, 0, len(list))
	for _, r := range list {
		names = append(names, r.Name)
	}
	assert.Equal(t, []string{"甲", "乙同序A", "乙同序B", "丙"}, names)
}

// 登记页要能看到并重新上线已下线的站点，故 List 不得在 SQL 层过滤 enabled。
func TestListMonitorSitesIncludesDisabled(t *testing.T) {
	s := newTestStore(t)
	_, err := s.CreateMonitorSite(MonitorSite{Name: "上线站", URL: "http://10.0.0.1", Enabled: true})
	require.NoError(t, err)
	_, err = s.CreateMonitorSite(MonitorSite{Name: "下线站", URL: "http://10.0.0.2", Enabled: false})
	require.NoError(t, err)

	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.True(t, list[0].Enabled)
	assert.False(t, list[1].Enabled)
}

func TestUpdateMonitorSiteMissingRow(t *testing.T) {
	s := newTestStore(t)
	ok, err := s.UpdateMonitorSite(MonitorSite{ID: 999, Name: "x", URL: "http://10.0.0.1"})
	require.NoError(t, err)
	assert.False(t, ok, "不存在的 id 必须回 false，handler 据此回 404 而非静默成功")
}

// 空表必须返回空切片而非 nil：JSON 序列化后是 [] 而非 null，前端 Array.isArray 才成立。
func TestListMonitorSitesEmptyIsSlice(t *testing.T) {
	s := newTestStore(t)
	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.NotNil(t, list)
	assert.Empty(t, list)
}

// purpose 时期已登记的站点必须自动出现在新表里，否则用户升级后监控 tab 突然空了。
func TestMigrateMonitorSitesFromLinked(t *testing.T) {
	s := newTestStore(t)
	_, err := s.CreateLinked(LinkedSite{
		Name: "模型智力测评", URL: "https://cctest.example.com", Category: "linked",
		Purpose: "model_intel", Sort: 1, Enabled: true,
	})
	require.NoError(t, err)
	_, err = s.CreateLinked(LinkedSite{
		Name: "可用性监控", URL: "https://cctest.example.com/availability", Category: "linked",
		Purpose: "availability", Sort: 2, Enabled: true,
	})
	require.NoError(t, err)
	// 无用途的普通书签不该被搬进监控表。
	_, err = s.CreateLinked(LinkedSite{Name: "北京主站", URL: "https://a.com", Category: "linked", Enabled: true})
	require.NoError(t, err)

	n, err := s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "模型智力", list[0].Name, "名称取 purpose 短译名，源站点长名进 note")
	assert.Equal(t, "https://cctest.example.com", list[0].URL)
	assert.Contains(t, list[0].Note, "模型智力测评")
	assert.Equal(t, "可用性", list[1].Name)
	assert.Equal(t, "https://cctest.example.com/availability", list[1].URL)
}

// 删除是合法操作：运维判断旧测评站已退役、删掉它之后，重启不得把它灌回来。
// 这是「新表行数」当水位的致命缺陷——删空后水位归零，迁移误判成「还没迁过」。
func TestMigrateMonitorSitesDoesNotResurrectDeleted(t *testing.T) {
	s := newTestStore(t)
	_, err := s.CreateLinked(LinkedSite{
		Name: "旧测评站", URL: "https://old.example", Category: "linked",
		Purpose: "model_intel", Enabled: true,
	})
	require.NoError(t, err)

	n, err := s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	require.Equal(t, 1, n)
	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.Len(t, list, 1)

	require.NoError(t, s.DeleteMonitorSite(list[0].ID))

	// 重启（等价于再跑一次迁移）
	n2, err := s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	assert.Zero(t, n2, "删空后重启不得重新灌入")

	after, err := s.ListMonitorSites()
	require.NoError(t, err)
	assert.Empty(t, after, "已退役的站点不得复活成指向死地址的分段")
}

// 迁移成功后源行的 purpose 必须被清空：它是「已消费」标记，
// 留着会让下一次迁移把同样的行再搬一遍。
func TestMigrateMonitorSitesClearsSourcePurpose(t *testing.T) {
	s := newTestStore(t)
	id, err := s.CreateLinked(LinkedSite{
		Name: "测评站", URL: "https://t.example", Category: "linked",
		Purpose: "model_intel", Enabled: true,
	})
	require.NoError(t, err)

	_, err = s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)

	src, found, err := s.GetLinked(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Empty(t, src.Purpose, "搬运完成后源标注应清空")
	assert.Equal(t, "测评站", src.Name, "只清 purpose，书签本身保持可用")
	assert.Equal(t, "https://t.example", src.URL)
}

// 迁移整段必须原子：任一条插入失败则全部回滚，源 purpose 保持原样以便下次重试。
// 否则第 2 条失败时第 1 条已落库，重启后水位非零直接跳过，第 2 条永远丢失
// （而日志里那条 warn 早就滚掉了，用户看到少一个分段却无从排查）。
func TestMigrateMonitorSitesIsAtomic(t *testing.T) {
	s := newTestStore(t)
	for _, spec := range []struct{ name, purpose string }{
		{"智力站", "model_intel"}, {"可用站", "availability"},
	} {
		_, err := s.CreateLinked(LinkedSite{
			Name: spec.name, URL: "https://x.example", Category: "linked",
			Purpose: spec.purpose, Enabled: true,
		})
		require.NoError(t, err)
	}

	// 把目标表换成一个列不兼容的同名表，令 INSERT 必然失败。
	_, err := s.db.Exec(`DROP TABLE ds_monitor_sites`)
	require.NoError(t, err)
	_, err = s.db.Exec(`CREATE TABLE ds_monitor_sites (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)

	_, err = s.MigrateMonitorSitesFromLinked()
	require.Error(t, err, "插入失败必须向上报错而非静默半截")

	var remaining int
	require.NoError(t, s.db.QueryRow(
		`SELECT COUNT(*) FROM ds_linked_sites WHERE purpose != ''`).Scan(&remaining))
	assert.Equal(t, 2, remaining, "失败后源标注必须保留，供下次重试")
}

// 迁移必须幂等且不覆盖用户后续改动：源标注已清空就整段跳过。
func TestMigrateMonitorSitesIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	_, err := s.CreateLinked(LinkedSite{
		Name: "模型智力测评", URL: "https://cctest.example.com", Category: "linked",
		Purpose: "model_intel", Enabled: true,
	})
	require.NoError(t, err)

	n, err := s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	require.Equal(t, 1, n)

	// 模拟用户改名 + 改 URL，再跑一次迁移（等价于重启）。
	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.Len(t, list, 1)
	edited := list[0]
	edited.Name, edited.URL = "我改过的名字", "http://10.1.2.3:8080"
	ok, err := s.UpdateMonitorSite(edited)
	require.NoError(t, err)
	require.True(t, ok)

	n, err = s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	assert.Zero(t, n, "源标注已清空时不得再搬")

	after, err := s.ListMonitorSites()
	require.NoError(t, err)
	require.Len(t, after, 1, "不得插出重复行")
	assert.Equal(t, "我改过的名字", after[0].Name, "用户改动不得被迁移覆盖")
	assert.Equal(t, "http://10.1.2.3:8080", after[0].URL)
}

// 源表没有 purpose 行时迁移是无操作，不该建出空壳行。
func TestMigrateMonitorSitesNoSource(t *testing.T) {
	s := newTestStore(t)
	_, err := s.CreateLinked(LinkedSite{Name: "北京主站", URL: "https://a.com", Category: "linked", Enabled: true})
	require.NoError(t, err)

	n, err := s.MigrateMonitorSitesFromLinked()
	require.NoError(t, err)
	assert.Zero(t, n)
	list, err := s.ListMonitorSites()
	require.NoError(t, err)
	assert.Empty(t, list)
}
