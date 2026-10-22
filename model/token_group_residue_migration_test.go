package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestMigrateCleanupTokenGroupResidue_E2E 在真实 SQLite 库上端到端验证清理迁移：
// 建表、塞入含残留的令牌与 GroupRatio option、跑迁移、读回核对。
func TestMigrateCleanupTokenGroupResidue_E2E(t *testing.T) {
	origDB := DB
	origKeyCol := commonKeyCol
	t.Cleanup(func() {
		DB = origDB
		commonKeyCol = origKeyCol
	})

	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	DB = db
	commonKeyCol = "`key`"

	require.NoError(t, db.AutoMigrate(&Token{}, &Option{}))
	require.NoError(t, db.Exec("DELETE FROM tokens").Error)
	require.NoError(t, db.Exec("DELETE FROM options").Error)

	// 系统现存分组：default / A / B（X 与 Y 已不存在）
	require.NoError(t, db.Create(&Option{
		Key:   "GroupRatio",
		Value: `{"default":1,"A":0.5,"B":0.8}`,
	}).Error)

	seed := []Token{
		{Id: 1, Key: "k1", Name: "首位残留", Group: "X", Groups: `["X","A"]`},
		{Id: 2, Key: "k2", Name: "非首位残留", Group: "A", Groups: `["A","X"]`},
		{Id: 3, Key: "k3", Name: "全部失效", Group: "X", Groups: `["X","Y"]`},
		{Id: 4, Key: "k4", Name: "健康令牌", Group: "A", Groups: `["A","B"]`},
		{Id: 5, Key: "k5", Name: "auto令牌", Group: "auto", Groups: `["auto","A"]`},
		{Id: 6, Key: "k6", Name: "本就无分组", Group: "", Groups: ""},
	}
	for i := range seed {
		require.NoError(t, db.Create(&seed[i]).Error)
	}

	require.NoError(t, migrateCleanupTokenGroupResidue())

	expect := map[int]struct {
		group  string
		groups string
	}{
		1: {"A", `["A"]`},
		2: {"A", `["A"]`},
		3: {"", ""},
		4: {"A", `["A","B"]`},
		5: {"auto", `["auto","A"]`},
		6: {"", ""},
	}
	for id, want := range expect {
		var got Token
		require.NoError(t, db.Where("id = ?", id).First(&got).Error)
		assert.Equal(t, want.group, got.Group, "token %d group", id)
		assert.Equal(t, want.groups, got.Groups, "token %d groups", id)
	}

	// 幂等：二次运行不得改变任何行
	require.NoError(t, migrateCleanupTokenGroupResidue())
	for id, want := range expect {
		var got Token
		require.NoError(t, db.Where("id = ?", id).First(&got).Error)
		assert.Equal(t, want.group, got.Group, "token %d group after rerun", id)
		assert.Equal(t, want.groups, got.Groups, "token %d groups after rerun", id)
	}
}

// TestMigrateCleanupTokenGroupResidue_SkipsWhenGroupRatioUnreliable GroupRatio 缺失或损坏时必须整体跳过，
// 绝不可按「全部失效」清空令牌分组。
func TestMigrateCleanupTokenGroupResidue_SkipsWhenGroupRatioUnreliable(t *testing.T) {
	origDB := DB
	origKeyCol := commonKeyCol
	t.Cleanup(func() {
		DB = origDB
		commonKeyCol = origKeyCol
	})

	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	DB = db
	commonKeyCol = "`key`"
	require.NoError(t, db.AutoMigrate(&Token{}, &Option{}))

	cases := []struct {
		name     string
		optValue *string
	}{
		{"option记录不存在", nil},
		{"option值为空串", strPtr("")},
		{"option值为损坏JSON", strPtr("{not json")},
		{"option值为空对象", strPtr("{}")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.Exec("DELETE FROM tokens").Error)
			require.NoError(t, db.Exec("DELETE FROM options").Error)
			if tc.optValue != nil {
				require.NoError(t, db.Create(&Option{Key: "GroupRatio", Value: *tc.optValue}).Error)
			}
			require.NoError(t, db.Create(&Token{Id: 1, Key: "k1", Group: "A", Groups: `["A","B"]`}).Error)

			require.NoError(t, migrateCleanupTokenGroupResidue())

			var got Token
			require.NoError(t, db.Where("id = ?", 1).First(&got).Error)
			assert.Equal(t, "A", got.Group, "无法判定分组全集时不得改写")
			assert.Equal(t, `["A","B"]`, got.Groups)
		})
	}
}

func strPtr(s string) *string { return &s }
