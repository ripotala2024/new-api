package server

import "testing"

// TestFeatureGroupAssignsAll 验证所有已知 feature 都有分组归属，且分组顺序固定。
func TestFeatureGroupAssignsAll(t *testing.T) {
	ids := []string{
		"chquality", "dashboard", "channel",
		"balance", "logaggr",
		"logdegrade", "sqltpl",
		"modeltest", "alert", "benchmark",
		"portal", "report",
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
	// maintenance 已下线，应落其他组
	if groupOf("maintenance") != groupOther {
		t.Errorf("maintenance 已下线，应落其他组，实际 %q", groupOf("maintenance"))
	}
	// 分组顺序：渠道 < 监控 < 运维 < 测试 < 入口 < 其他
	if !(groupOrder(groupChannel) < groupOrder(groupMonitor) &&
		groupOrder(groupMonitor) < groupOrder(groupOps) &&
		groupOrder(groupOps) < groupOrder(groupTest) &&
		groupOrder(groupTest) < groupOrder(groupEntry) &&
		groupOrder(groupEntry) < groupOrder(groupOther)) {
		t.Error("分组顺序不符合 渠道<监控<运维<测试<入口<其他")
	}
}
