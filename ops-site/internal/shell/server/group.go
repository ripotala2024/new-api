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
// 外部分析站和监测站的运营页面由 shellNav 注入；本地仍挂载的监控模块只为合并页提供数据。
// 日志降级、渠道质量等暂时下线，不在这里暴露入口。
var featureGroup = map[string]string{
	"dashboard":          groupChannel,
	"channel":            groupChannel,
	"logaggr":            groupMonitor,
	"errmon":             groupMonitor,
	"billingalert":       groupMonitor,
	"latmon":             groupMonitor,
	"tokenaggr":          groupMonitor,
	"userbalance":        groupMonitor,
	"datasource-monitor": groupMonitor, // 虚拟项：余额监控，指向 datasource 的 /monitor 子页，复用 datasource 权限
	"chquality":          groupOperate,
	"datasource":         groupOps,
	"logdegrade":         groupOps,
	"logsync":            groupOps,
	"sqltpl":             groupOps,
	"modeltest":          groupTest,
	"alert":              groupOps,
	"benchmark":          groupTest,
	"analytics-overview": groupChannel,
	"analytics-rank":     groupChannel,
	"analytics-bills":    groupChannel,
	"analytics-logs":     groupMonitor,
	"analytics-error-governance": groupMonitor,
	"error-monitor":      groupMonitor,
	"balance-monitor":    groupMonitor,
	"probe-intelligence": groupTest,
	"probe-availability": groupTest,
	"ops-sites":          groupOps,
	"admin":              groupOps,
	"dingtalk-admin": groupOps,
}

// navExcludedIDs 登记挂载了路由但不进导航列表的 feature。
// 排除只影响 /api/nav 与 /api/features 的列表内容——路由挂载与鉴权一概不受影响。
// mhome 是移动端入口页（底部 tab 的「首页」），出现在 PC 侧栏只是一项无意义跳转。
var navExcludedIDs = map[string]bool{
	"mhome": true,
}

// shellHiddenIDs 是已合并或已由外部站点接管的旧入口。合并页依赖的底层路由仍保留，
// 但 /api/nav 与 /api/features 不再把它们作为独立菜单暴露。
// dashboard/tokenaggr 等彻底下线的 feature 已从 allFeatures 移除；alert 是唯一的通知管理入口。
var shellHiddenIDs = map[string]bool{
	"dashboard":          true,
	"chquality":          true,
	"logaggr":            true,
	"errmon":             true,
	"billingalert":       true,
	"latmon":             true,
	"tokenaggr":          true,
	"userbalance":        true,
	"datasource-monitor": true,
	"logdegrade":         true,
}

// navExcluded 判断 feature 是否不进导航列表。
func navExcluded(id string) bool { return navExcludedIDs[id] }

// authzExemptIDs 登记不要求 RBAC 权限行的 feature（登录仍然必需）。
//
// 只有同时满足三条的 feature 才可登记：自身不持有数据、没有写接口、页面内容完全来自
// 已过权限过滤的其它接口。mhome 是典型——它只是渲染 /api/nav 的入口网格与一个外站
// iframe 聚合页，看得见什么完全由用户自己的 nav 权限决定。
//
// 不登记的后果不是「更安全」而是「不可用」：mhome 被 navExcluded 排除出 nav 与
// features 列表，运维不会为它单独授权；而既有角色也拿不到新 feature 的权限行
// （authz.NewStore 只在 ops_role 为空时播种），于是所有非超管账号在移动端首页上拿 403。
var authzExemptIDs = map[string]bool{
	"mhome": true,
}

// authzExempt 判断 feature 是否免 RBAC 权限行校验。
func authzExempt(id string) bool { return authzExemptIDs[id] }

// groupOrderMap 决定分组在侧栏的先后；未知组落最后。
// 侧栏展示名称在 groupTitle 中统一为新的四组信息架构；保留旧的内部 key，
// 这样旧路由、权限矩阵和迁移期测试仍能按 feature id 工作。
var groupOrderMap = map[string]int{
	groupChannel: 1, groupMonitor: 2, groupTest: 3, groupOps: 4, groupOperate: 5, groupEntry: 6, groupOther: 7,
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

// groupTitle 是运管站新的顶层信息架构。旧 feature 仍使用原来的分组 key，
// 但对用户统一显示为四个入口组。
func groupTitle(g string) string {
	switch g {
	case groupChannel:
		return "渠道与运营"
	case groupMonitor:
		return "日志与监控"
	case groupOperate:
		return "渠道与运营"
	case groupOps:
		return "系统与运维"
	case groupTest:
		return "测试与监测"
	default:
		return g
	}
}
