package logsync

// 同步状态常量，写入 logsync_rule.last_status，仅供 UI 回显。
const (
	StatusOK      = "ok"      // 本轮成功（含无新日志）
	StatusFailed  = "failed"  // 本轮失败，last_error 记原因
	StatusRunning = "running" // 本轮进行中
)

// Rule 是一条日志同步规则：把 SrcStation 的日志归档到 DstStation。
type Rule struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	SrcStation string `json:"src_station"`
	DstStation string `json:"dst_station"`
	// LogType 为官方 log type：0=全部，1充值 2消费 3管理 4系统 5错误。
	LogType int  `json:"log_type"`
	Enabled bool `json:"enabled"`
	// CursorSec 是已同步到的日志 created_at（秒）。下一轮从此处回退一个重叠窗口重新拉取，
	// 靠目标站 (site, request_id) 幂等去重，以覆盖上游落库延迟导致的迟到日志。
	CursorSec   int64  `json:"cursor_sec"`
	LastRunAt   int64  `json:"last_run_at"`
	LastStatus  string `json:"last_status"`
	LastError   string `json:"last_error"`
	SyncedTotal int64  `json:"synced_total"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// RuleView 是列表接口的展示 DTO：在 Rule 之上补站点展示名，
// 避免前端为了显示站名再单独请求一次站点列表并自行 join。
type RuleView struct {
	Rule
	SrcStationName string `json:"src_station_name"`
	DstStationName string `json:"dst_station_name"`
	// LogTypeName 是 LogType 的可读名（"全部" / "消费" 等）。
	LogTypeName string `json:"log_type_name"`
}

// logTypeNames 官方 log type → 可读名。0 表示不限类型。
var logTypeNames = map[int]string{
	0: "全部", 1: "充值", 2: "消费", 3: "管理", 4: "系统", 5: "错误",
}

// logTypeName 返回 log type 的可读名，未知值回落「未知」。
func logTypeName(t int) string {
	if n, ok := logTypeNames[t]; ok {
		return n
	}
	return "未知"
}

// SyncStat 是单条规则单轮同步的结果统计。
type SyncStat struct {
	Fetched  int   `json:"fetched"`  // 从源站拉到的条数
	Inserted int   `json:"inserted"` // 目标站实际写入条数
	Skipped  int   `json:"skipped"`  // 目标站判定已存在而跳过的条数
	FromSec  int64 `json:"from_sec"` // 本轮窗口左边界
	ToSec    int64 `json:"to_sec"`   // 本轮窗口右边界
}
