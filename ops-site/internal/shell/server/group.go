package server

// 分组键（中文展示名直接用作 key，渲染时即标题）。
const (
	groupChannel = "渠道"
	groupMonitor = "监控"
	groupOperate = "运营"
	groupOps     = "运维"
	groupTest    = "测试"
	groupEntry   = "入口"
	groupOther   = "其他"
)

// featureGroup 是 feature id → 分组键 的映射。
// 「渠道」组聚合渠道健康总览 → 渠道管理；渠道质量迁入「运营」组。
// 日志降级迁入「运维」组（规则类设置），日志归集加入「监控」组。
// portal（关联系统）迁入「入口」组：其站点在侧栏动态展开为子菜单，iframe 承载。
var featureGroup = map[string]string{
	"dashboard":  groupChannel,
	"channel":    groupChannel,
	"balance":    groupMonitor,
	"logaggr":    groupMonitor,
	"chquality":  groupOperate,
	"station":    groupOps,
	"logdegrade": groupOps,
	"sqltpl":     groupOps,
	"portal":     groupEntry,
	"modeltest":  groupTest,
	"alert":      groupTest,
	"benchmark":  groupTest,
}

// groupOrderMap 决定分组在侧栏的先后；未知组落最后。
// 顺序：渠道 → 监控 → 运营 → 入口 → 运维 → 测试。
var groupOrderMap = map[string]int{
	groupChannel: 1, groupMonitor: 2, groupOperate: 3, groupEntry: 4, groupOps: 5, groupTest: 6, groupOther: 7,
}

// groupOf 返回 feature 的分组键，未登记的落「其他」。
func groupOf(id string) string {
	if g, ok := featureGroup[id]; ok {
		return g
	}
	return groupOther
}

// groupOrder 返回分组排序权重，未知组排在最后。
func groupOrder(g string) int {
	if o, ok := groupOrderMap[g]; ok {
		return o
	}
	return 99
}
