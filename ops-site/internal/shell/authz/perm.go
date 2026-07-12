package authz

import "strings"

const (
	LevelRead  = "read"
	LevelWrite = "write"
)

// IsWriteMethod 判定 HTTP 方法是否为写操作。
func IsWriteMethod(method string) bool {
	switch strings.ToUpper(method) {
	case "POST", "PUT", "DELETE", "PATCH":
		return true
	default:
		return false
	}
}

// Allow 按角色对某 feature 的 level 与请求方法判定是否放行。
// level 为空表示无权限。
func Allow(level, method string) bool {
	switch level {
	case LevelWrite:
		return true // 写权限读写皆可
	case LevelRead:
		return !IsWriteMethod(method) // 读权限仅放行读方法
	default:
		return false
	}
}

// FeatureIDFromPath 从 "/f/<id>/..." 提取 feature id。
func FeatureIDFromPath(path string) (string, bool) {
	const p = "/f/"
	if !strings.HasPrefix(path, p) {
		return "", false
	}
	rest := path[len(p):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}
