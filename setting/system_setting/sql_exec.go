package system_setting

import (
	"strconv"
	"strings"
)

// SQL 执行接口的全局配置。
// 这些变量被 model.InitOptionMap 初始化，被 model.updateOptionMap 同步更新。
var (
	SqlExecEnabled          = false
	SqlExecGlobalAllowedIPs = []string{} // CIDR 列表
	SqlExecMaxRowsHardLimit = 10000
	SqlExecLogRetentionDays = 90
)

// SyncSqlExecEnabled 由 model.updateOptionMap 调用
func SyncSqlExecEnabled(val string) {
	SqlExecEnabled, _ = strconv.ParseBool(val)
}

func SyncSqlExecGlobalAllowedIPs(val string) {
	SqlExecGlobalAllowedIPs = parseSqlExecCsvList(val)
}

func SyncSqlExecMaxRowsHardLimit(val string) {
	if n, err := strconv.Atoi(val); err == nil && n > 0 {
		SqlExecMaxRowsHardLimit = n
	}
}

func SyncSqlExecLogRetentionDays(val string) {
	if n, err := strconv.Atoi(val); err == nil && n > 0 {
		SqlExecLogRetentionDays = n
	}
}

func parseSqlExecCsvList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
