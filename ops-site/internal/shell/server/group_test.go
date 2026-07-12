package server

import "testing"

// TestFeatureGroupAssignsAll 验证所有已知 feature 都有分组归属，且分组顺序固定。
func TestFeatureGroupAssignsAll(t *testing.T) {
	ids := []string{
		"chquality", "dashboard", "channel",
		"balance", "logaggr",
		"logdegrade", "sqltpl",
		"modeltest", "alert", "benchmark",
		"portal",
	}
	for _, id := range ids {
		if g := groupOf(id); g == "" {
			t.Errorf("feature %q 无分组归属", id)
		}
	}
	// 未知 feature 落「其他」组，不丢失。
	if groupOf("unknown_xyz") != groupOther {
		t.Errorf("未知 feature 应落 %q 组", groupOther)
	}
	// logdegrade 属运维组
	if groupOf("logdegrade") != groupOps {
		t.Errorf("logdegrade 应属运维组，实际 %q", groupOf("logdegrade"))
	}
	// logaggr 属监控组
	if groupOf("logaggr") != groupMonitor {
		t.Errorf("logaggr 应属监控组，实际 %q", groupOf("logaggr"))
	}
	// chquality 迁入运营组
	if groupOf("chquality") != groupOperate {
		t.Errorf("chquality 应属运营组，实际 %q", groupOf("chquality"))
	}
	// maintenance 已下线，应落其他组
	if groupOf("maintenance") != groupOther {
		t.Errorf("maintenance 已下线，应落其他组，实际 %q", groupOf("maintenance"))
	}
	// portal（关联系统）迁入入口组：站点在侧栏动态展开为子菜单
	if groupOf("portal") != groupEntry {
		t.Errorf("portal 应属入口组，实际 %q", groupOf("portal"))
	}
	// 分组顺序：渠道 < 监控 < 运营 < 入口 < 运维 < 测试 < 其他
	if !(groupOrder(groupChannel) < groupOrder(groupMonitor) &&
		groupOrder(groupMonitor) < groupOrder(groupOperate) &&
		groupOrder(groupOperate) < groupOrder(groupEntry) &&
		groupOrder(groupEntry) < groupOrder(groupOps) &&
		groupOrder(groupOps) < groupOrder(groupTest) &&
		groupOrder(groupTest) < groupOrder(groupOther)) {
		t.Error("分组顺序不符合 渠道<监控<运营<入口<运维<测试<其他")
	}
}
