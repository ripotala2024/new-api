package server

// 分组键（中文展示名直接用作 key，渲染时即标题）。
const (
	groupMonitor = "监控"
	groupOps     = "运维"
	groupTest    = "测试"
	groupEntry   = "入口"
	groupOther   = "其他"
)

// featureGroup 是 feature id → 分组键 的映射（spec §2.1 四分组）。
var featureGroup = map[string]string{
	"dashboard":   groupMonitor,
	"balance":     groupMonitor,
	"logdegrade":  groupMonitor,
	"channel":     groupOps,
	"maintenance": groupOps,
	"sqltpl":      groupOps,
	"modeltest":   groupTest,
	"alert":       groupTest,
	"benchmark":   groupTest,
	"portal":      groupEntry,
	"report":      groupEntry,
}

// groupOrderMap 决定分组在侧栏的先后；未知组落最后。
var groupOrderMap = map[string]int{
	groupMonitor: 1, groupOps: 2, groupTest: 3, groupEntry: 4, groupOther: 5,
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
