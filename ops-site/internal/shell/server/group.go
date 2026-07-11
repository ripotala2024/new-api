package server

// 分组键（中文展示名直接用作 key，渲染时即标题）。
const (
	groupChannel = "渠道"
	groupMonitor = "监控"
	groupOps     = "运维"
	groupTest    = "测试"
	groupEntry   = "入口"
	groupOther   = "其他"
)

// featureGroup 是 feature id → 分组键 的映射。
// 「渠道」组聚合渠道全链路：质量评判 → 健康总览 → 渠道管理。
// 日志降级迁入「运维」组（规则类设置），日志归集加入「监控」组。
var featureGroup = map[string]string{
	"chquality":  groupChannel,
	"dashboard":  groupChannel,
	"channel":    groupChannel,
	"balance":    groupMonitor,
	"logaggr":    groupMonitor,
	"station":    groupOps,
	"logdegrade": groupOps,
	"sqltpl":     groupOps,
	"modeltest":  groupTest,
	"alert":      groupTest,
	"benchmark":  groupTest,
	"portal":     groupEntry,
	"report":     groupEntry,
}

// groupOrderMap 决定分组在侧栏的先后；未知组落最后。
var groupOrderMap = map[string]int{
	groupChannel: 1, groupMonitor: 2, groupOps: 3, groupTest: 4, groupEntry: 5, groupOther: 6,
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
