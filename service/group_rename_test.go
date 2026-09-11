package service

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requirePG 跳过非 PG 集成模式（SQL_DSN 未设或 DB 未初始化）。
func requirePG(t *testing.T) {
	t.Helper()
	if os.Getenv("SQL_DSN") == "" || model.DB == nil {
		t.Skip("PG integration test skipped; set SQL_DSN to a PostgreSQL DSN to run")
	}
}

// cleanupRenameRows 清除测试用的临时分组数据，确保用例可重复运行。
// 注意：此函数只负责 tokens/users/abilities/channels，不动 options 表
// （options 由各测试自身 t.Cleanup 备份/还原，避免破坏 dev 环境的真实配置）。
func cleanupRenameRows(t *testing.T, names ...string) {
	t.Helper()
	if model.DB == nil {
		return
	}
	groupCol := model.GetGroupCol()
	for _, n := range names {
		_ = model.DB.Exec("DELETE FROM tokens WHERE "+groupCol+" = ?", n).Error
		_ = model.DB.Exec("DELETE FROM users WHERE "+groupCol+" = ?", n).Error
		_ = model.DB.Exec("DELETE FROM abilities WHERE "+groupCol+" = ?", n).Error
		// channels 多值 CSV 精确匹配（避免 "def" 误伤 "default"）
		// 匹配 4 种位置：
		//   1) group = name
		//   2) group LIKE 'name,%'   (开头)
		//   3) group LIKE '%,name,%' (中间)
		//   4) group LIKE '%,name'   (末尾)
		_ = model.DB.Exec(
			"DELETE FROM channels WHERE "+groupCol+" = ? OR "+groupCol+" LIKE ? OR "+groupCol+" LIKE ? OR "+groupCol+" LIKE ?",
			n, n+",%", "%,"+n+",%", "%,"+n,
		).Error
	}
}

// uniqueSuffix 生成 unix-nano 后缀，避免多 worktree 并发跑 PG 集成测时串扰。
func uniqueSuffix() string {
	return fmt.Sprintf("_%d", time.Now().UnixNano())
}

func TestValidateRename_OldEqualsNew(t *testing.T) {
	err := validateRename("vip", "vip")
	if err == nil || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("expected same-name error, got %v", err)
	}
}

func TestValidateRename_ReservedOld(t *testing.T) {
	err := validateRename("default", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
	err = validateRename("auto", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
}

func TestValidateRename_EmptyName(t *testing.T) {
	err := validateRename("", "newname")
	if err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("expected empty-old error, got %v", err)
	}
	err = validateRename("oldname", "")
	if err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("expected empty-new error, got %v", err)
	}
}

func TestValidateRename_NewContainsComma(t *testing.T) {
	err := validateRename("vip", "new,name")
	if err == nil || !strings.Contains(err.Error(), "逗号") {
		t.Fatalf("expected comma error, got %v", err)
	}
}

func TestValidateRename_NewTooLong(t *testing.T) {
	long := strings.Repeat("a", 65)
	err := validateRename("vip", long)
	if err == nil || !strings.Contains(err.Error(), "长度") {
		t.Fatalf("expected length error, got %v", err)
	}
}

func TestValidateRename_NewIsReserved(t *testing.T) {
	err := validateRename("vip", "default")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-new error, got %v", err)
	}
}

func TestValidateRename_HappyPath(t *testing.T) {
	if err := validateRename("vip", "premium"); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// PG 集成测：需要 SQL_DSN 指向真实 PostgreSQL 才会跑。
// 验证 PG 下 "group" 列引号、JSON 顺序、事务回滚等真实行为。
// ---------------------------------------------------------------------------

func TestRenameGroup_HappyPath_PG(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	oldName := "rename_pg_old" + suffix
	newName := "rename_pg_new" + suffix

	cleanupRenameRows(t, oldName, newName)
	t.Cleanup(func() { cleanupRenameRows(t, oldName, newName) })

	// GroupRatio 备份/还原：避免破坏 dev 环境真实配置
	keyCol := model.GetKeyCol()
	var origOpt model.Option
	origOptExists := false
	if err := model.DB.Where(keyCol+" = ?", "GroupRatio").First(&origOpt).Error; err == nil {
		origOptExists = true
	}
	t.Cleanup(func() {
		if origOptExists {
			_ = model.DB.Exec(
				"UPDATE options SET value = ? WHERE "+keyCol+" = ?",
				origOpt.Value, "GroupRatio",
			).Error
		} else {
			_ = model.DB.Exec("DELETE FROM options WHERE "+keyCol+" = ?", "GroupRatio").Error
		}
	})

	// seed: 1 token / 1 user / 1 channel(多值) / 1 ability / 1 option(GroupRatio)
	tk := &model.Token{
		UserId:      99001,
		Key:         "sk-pg-rename-token" + suffix,
		Status:      1,
		Name:        "tk_for_rename_pg" + suffix,
		ExpiredTime: -1,
		Group:       oldName,
	}
	if err := model.DB.Create(tk).Error; err != nil {
		t.Fatalf("seed token: %v", err)
	}

	usr := &model.User{
		Username: "rename_pg_user" + suffix,
		Password: "pwd_placeholder",
		Status:   1,
		Group:    oldName,
	}
	if err := model.DB.Create(usr).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	ch := &model.Channel{
		Type:   1,
		Key:    "sk-pg-rename-channel" + suffix,
		Status: 1,
		Name:   "ch_for_rename_pg" + suffix,
		Group:  "default," + oldName + ",svip",
	}
	if err := model.DB.Create(ch).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}

	abi := &model.Ability{
		Group:     oldName,
		Model:     "model_for_rename_pg" + suffix,
		ChannelId: ch.Id,
		Enabled:   true,
	}
	if err := model.DB.Create(abi).Error; err != nil {
		t.Fatalf("seed ability: %v", err)
	}

	// option：GroupRatio 包含 oldName。upsert 用 ON CONFLICT 兜底。
	groupRatioJSON := `{"default":1,"` + oldName + `":1.5,"svip":2}`
	if err := model.DB.Exec(
		"INSERT INTO options ("+keyCol+", value) VALUES (?, ?) ON CONFLICT ("+keyCol+") DO UPDATE SET value = EXCLUDED.value",
		"GroupRatio", groupRatioJSON,
	).Error; err != nil {
		t.Fatalf("seed option: %v", err)
	}

	// 调用 RenameGroup
	res, err := RenameGroup(oldName, newName, false)
	if err != nil {
		t.Fatalf("RenameGroup failed: %v", err)
	}
	if res.Tokens != 1 || res.Users != 1 || res.Channels != 1 || res.Abilities != 1 {
		t.Fatalf("counts mismatch: %+v", res)
	}
	if len(res.OptionsUpdated) == 0 {
		t.Fatalf("expected at least one option updated, got %v", res.OptionsUpdated)
	}
	foundGR := false
	for _, k := range res.OptionsUpdated {
		if k == "GroupRatio" {
			foundGR = true
			break
		}
	}
	if !foundGR {
		t.Fatalf("GroupRatio not in OptionsUpdated: %v", res.OptionsUpdated)
	}

	// DB 实际值校验
	var gotToken model.Token
	if err := model.DB.Where("id = ?", tk.Id).First(&gotToken).Error; err != nil {
		t.Fatalf("read token: %v", err)
	}
	if gotToken.Group != newName {
		t.Fatalf("token.group = %q, want %q", gotToken.Group, newName)
	}

	var gotUser model.User
	if err := model.DB.Where("id = ?", usr.Id).First(&gotUser).Error; err != nil {
		t.Fatalf("read user: %v", err)
	}
	if gotUser.Group != newName {
		t.Fatalf("user.group = %q, want %q", gotUser.Group, newName)
	}

	var gotChannel model.Channel
	if err := model.DB.Where("id = ?", ch.Id).First(&gotChannel).Error; err != nil {
		t.Fatalf("read channel: %v", err)
	}
	if gotChannel.Group != "default,"+newName+",svip" {
		t.Fatalf("channel.group = %q, want %q", gotChannel.Group, "default,"+newName+",svip")
	}

	var abiCount int64
	groupCol := model.GetGroupCol()
	if err := model.DB.Table("abilities").Where(groupCol+" = ?", newName).Count(&abiCount).Error; err != nil {
		t.Fatalf("count ability: %v", err)
	}
	if abiCount != 1 {
		t.Fatalf("ability count under newName = %d, want 1", abiCount)
	}

	var gotOpt model.Option
	if err := model.DB.Where(keyCol+" = ?", "GroupRatio").First(&gotOpt).Error; err != nil {
		t.Fatalf("read option: %v", err)
	}
	if !strings.Contains(gotOpt.Value, newName) || strings.Contains(gotOpt.Value, oldName) {
		t.Fatalf("option value mismatch: got %q (must contain %q, must NOT contain %q)", gotOpt.Value, newName, oldName)
	}
}

func TestRenameGroup_DryRun_PG(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	oldName := "rename_pg_dryrun_old" + suffix
	newName := "rename_pg_dryrun_new" + suffix

	cleanupRenameRows(t, oldName, newName)
	t.Cleanup(func() { cleanupRenameRows(t, oldName, newName) })

	tk := &model.Token{
		UserId:      99002,
		Key:         "sk-pg-rename-dryrun" + suffix,
		Status:      1,
		Name:        "tk_for_dryrun_pg" + suffix,
		ExpiredTime: -1,
		Group:       oldName,
	}
	if err := model.DB.Create(tk).Error; err != nil {
		t.Fatalf("seed token: %v", err)
	}

	res, err := RenameGroup(oldName, newName, true)
	if err != nil {
		t.Fatalf("RenameGroup dryRun failed: %v", err)
	}
	if res.Tokens != 1 {
		t.Fatalf("dryRun result.Tokens = %d, want 1", res.Tokens)
	}

	// dryRun 应回滚 → DB 中 token 仍为 oldName
	var gotToken model.Token
	if err := model.DB.Where("id = ?", tk.Id).First(&gotToken).Error; err != nil {
		t.Fatalf("read token: %v", err)
	}
	if gotToken.Group != oldName {
		t.Fatalf("dryRun mutated DB: token.group = %q, want %q", gotToken.Group, oldName)
	}
}

// TestRenameGroup_ChannelMultiValue_NoFalseMatch
// 验证 channels 多值 group 不会发生前缀误伤。
// 直接走 renameChannelGroup + 事务回滚，避免污染全局。
func TestRenameGroup_ChannelMultiValue_NoFalseMatch(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	const groupDef = "default" // 真实保留分组，用于测试 "def" 前缀不应误伤
	groupVip := "vip" + suffix
	groupNewVip := "pro" + suffix

	// 注：这里 cleanup 不传 "def"/"ghi"（没有 seed 它们），只清理 vip/pro 后缀
	cleanupRenameRows(t, groupVip, groupNewVip)
	t.Cleanup(func() { cleanupRenameRows(t, groupVip, groupNewVip) })

	// seed: 一个 channel 同时含 default / vip_<suffix>
	ch := &model.Channel{
		Type:   1,
		Key:    "sk-pg-channel-multi" + suffix,
		Status: 1,
		Name:   "ch_for_multi_pg" + suffix,
		Group:  groupDef + "," + groupVip,
	}
	if err := model.DB.Create(ch).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	t.Cleanup(func() {
		_ = model.DB.Exec("DELETE FROM channels WHERE id = ?", ch.Id).Error
	})

	tx := model.DB.Begin()
	defer tx.Rollback()

	// "def" 不是 "default" 的真实分组成员，应不命中
	affected, err := renameChannelGroup(tx, "def", "ghi")
	if err != nil {
		t.Fatalf("renameChannelGroup(def→ghi): %v", err)
	}
	if affected != 0 {
		t.Fatalf("false prefix match: affected=%d for def→ghi (default should not match)", affected)
	}

	// "vip" 应精确命中
	affected, err = renameChannelGroup(tx, groupVip, groupNewVip)
	if err != nil {
		t.Fatalf("renameChannelGroup(vip→pro): %v", err)
	}
	if affected != 1 {
		t.Fatalf("expected 1 channel changed for vip→pro, got %d", affected)
	}
}

// TestRenameGroup_NewNameConflict
// spec §6.4：不做唯一性强制，rename 直接合并到 newName。
// 期望：no error，原本 oldName 行（1 行）被改为 newName，但 newName 仍可重复出现。
func TestRenameGroup_NewNameConflict(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	oldName := "conflict_old" + suffix
	newName := "conflict_new" + suffix

	cleanupRenameRows(t, oldName, newName)
	t.Cleanup(func() { cleanupRenameRows(t, oldName, newName) })

	tkOld := &model.Token{
		UserId:      99003,
		Key:         "sk-pg-conflict-old" + suffix,
		Status:      1,
		Name:        "tk_conflict_old" + suffix,
		ExpiredTime: -1,
		Group:       oldName,
	}
	if err := model.DB.Create(tkOld).Error; err != nil {
		t.Fatalf("seed tkOld: %v", err)
	}
	tkNew := &model.Token{
		UserId:      99004,
		Key:         "sk-pg-conflict-new" + suffix,
		Status:      1,
		Name:        "tk_conflict_new" + suffix,
		ExpiredTime: -1,
		Group:       newName,
	}
	if err := model.DB.Create(tkNew).Error; err != nil {
		t.Fatalf("seed tkNew: %v", err)
	}

	res, err := RenameGroup(oldName, newName, false)
	if err != nil {
		t.Fatalf("RenameGroup expected no error (no unique constraint), got %v", err)
	}
	if res.Tokens != 1 {
		t.Fatalf("expected Tokens=1 (only oldName affected), got %d", res.Tokens)
	}

	// 现在 newName 下应有 2 行（原有 1 + 改名 1）
	var count int64
	groupCol := model.GetGroupCol()
	if err := model.DB.Table("tokens").Where(groupCol+" = ?", newName).Count(&count).Error; err != nil {
		t.Fatalf("count tokens: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 tokens with group=%s, got %d", newName, count)
	}
}

// TestRenameTokenGroups_NonPrimaryPosition_PG 覆盖本次修复的核心场景：
// 旧名位于 groups 数组的非首位（主分组是别的分组），改名前该行完全不被
// WHERE group = oldName 命中，导致 groups 里残留悬空的旧分组名。
func TestRenameTokenGroups_NonPrimaryPosition_PG(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	groupPrimary := "primary" + suffix
	groupOld := "legacy" + suffix
	groupNew := "renamed" + suffix

	cleanupRenameRows(t, groupPrimary, groupOld, groupNew)
	t.Cleanup(func() { cleanupRenameRows(t, groupPrimary, groupOld, groupNew) })

	tk := &model.Token{
		UserId: 1,
		Key:    "pg-groups-nonprimary" + suffix,
		Name:   "tk_nonprimary" + suffix,
		Group:  groupPrimary,
		Groups: `["` + groupPrimary + `","` + groupOld + `"]`,
	}
	require.NoError(t, model.DB.Create(tk).Error, "seed token")
	t.Cleanup(func() {
		_ = model.DB.Exec("DELETE FROM tokens WHERE id = ?", tk.Id).Error
	})

	tx := model.DB.Begin()
	defer tx.Rollback()

	affected, err := renameTokenGroups(tx, groupOld, groupNew)
	require.NoError(t, err, "renameTokenGroups")
	require.EqualValues(t, 1, affected, "旧名在 groups 非首位时应命中该行")

	var got model.Token
	require.NoError(t, tx.First(&got, "id = ?", tk.Id).Error, "reload token")

	assert.Equal(t, []string{groupPrimary, groupNew}, got.GetGroupsList(),
		"groups 中的旧名应替换为新名且保持原顺序")
	assert.Equal(t, groupPrimary, got.Group,
		"旧名不在首位时主分组不应被改动")
}

// TestRenameTokenGroups_PrefixNoFalseMatch_PG 验证前缀相近的分组名不被误伤。
// 线上存在 "1-Claude专属-测试" 与 "1-Claude专属-测试2" 这类命名，
// 若用 SQL REPLACE 或字符串级替换会同时改掉后者。
func TestRenameTokenGroups_PrefixNoFalseMatch_PG(t *testing.T) {
	requirePG(t)
	suffix := uniqueSuffix()
	groupShort := "team" + suffix       // 待改名
	groupLong := "team" + suffix + "-x" // 以 groupShort 为前缀，不应被改
	groupNew := "squad" + suffix

	cleanupRenameRows(t, groupShort, groupLong, groupNew)
	t.Cleanup(func() { cleanupRenameRows(t, groupShort, groupLong, groupNew) })

	tk := &model.Token{
		UserId: 1,
		Key:    "pg-groups-prefix" + suffix,
		Name:   "tk_prefix" + suffix,
		Group:  groupLong,
		Groups: `["` + groupLong + `"]`,
	}
	require.NoError(t, model.DB.Create(tk).Error, "seed token")
	t.Cleanup(func() {
		_ = model.DB.Exec("DELETE FROM tokens WHERE id = ?", tk.Id).Error
	})

	tx := model.DB.Begin()
	defer tx.Rollback()

	// groupShort 是 groupLong 的前缀，LIKE 会粗筛命中，但精确比对应判定为不变更
	affected, err := renameTokenGroups(tx, groupShort, groupNew)
	require.NoError(t, err, "renameTokenGroups")
	assert.EqualValues(t, 0, affected, "仅前缀相同不应命中")

	var got model.Token
	require.NoError(t, tx.First(&got, "id = ?", tk.Id).Error, "reload token")
	assert.Equal(t, []string{groupLong}, got.GetGroupsList(), "前缀相近的分组名不应被改写")
	assert.Equal(t, groupLong, got.Group, "主分组不应被改写")
}
