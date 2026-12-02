package server

import "testing"

// TestFeatureGroupAssignsAll 验证所有已知 feature 都有分组归属，且分组顺序固定。
func TestFeatureGroupAssignsAll(t *testing.T) {
	ids := []string{
		"chquality", "dashboard", "channel",
		"logaggr", "userbalance",
		"logdegrade", "sqltpl",
		"modeltest", "alert", "benchmark",
		"datasource",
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
	// userbalance（主站用户/令牌额度监控）属监控组
	if groupOf("userbalance") != groupMonitor {
		t.Errorf("userbalance 应属监控组，实际 %q", groupOf("userbalance"))
	}
	// chquality 迁入运营组
	if groupOf("chquality") != groupOperate {
		t.Errorf("chquality 应属运营组，实际 %q", groupOf("chquality"))
	}
	// maintenance 已下线，应落其他组
	if groupOf("maintenance") != groupOther {
		t.Errorf("maintenance 已下线，应落其他组，实际 %q", groupOf("maintenance"))
	}
	// datasource（原 station/balance/portal 三合一）应属运维组
	if groupOf("datasource") != groupOps {
		t.Errorf("datasource 应属运维组，实际 %q", groupOf("datasource"))
	}
	// alert 统一作为通知中心归入系统与运维组。
	if groupOf("alert") != groupOps {
		t.Errorf("alert 应属运维组，实际 %q", groupOf("alert"))
	}
	// 新菜单顺序：渠道与运营 < 日志与监控 < 测试与监测 < 系统与运维。
	if !(groupOrder(groupChannel) < groupOrder(groupMonitor) &&
		groupOrder(groupMonitor) < groupOrder(groupTest) &&
		groupOrder(groupTest) < groupOrder(groupOps) &&
		groupOrder(groupOps) < groupOrder(groupOperate) &&
		groupOrder(groupOperate) < groupOrder(groupEntry) &&
		groupOrder(groupEntry) < groupOrder(groupOther)) {
		t.Error("分组顺序不符合 渠道与运营<日志与监控<测试与监测<系统与运维")
	}
}
