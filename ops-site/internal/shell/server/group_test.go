package server

import "testing"

// TestFeatureGroupAssignsAll 验证所有已知 feature 都有分组归属，且分组顺序固定。
func TestFeatureGroupAssignsAll(t *testing.T) {
	ids := []string{
		"chquality", "dashboard", "channel", "logdegrade",
		"balance",
		"maintenance", "sqltpl",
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
	// 分组顺序：渠道 < 监控 < 运维 < 测试 < 入口 < 其他
	if !(groupOrder(groupChannel) < groupOrder(groupMonitor) &&
		groupOrder(groupMonitor) < groupOrder(groupOps) &&
		groupOrder(groupOps) < groupOrder(groupTest) &&
		groupOrder(groupTest) < groupOrder(groupEntry) &&
		groupOrder(groupEntry) < groupOrder(groupOther)) {
		t.Error("分组顺序不符合 渠道<监控<运维<测试<入口<其他")
	}
}
