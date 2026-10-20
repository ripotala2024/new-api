package availability

import "net/http"

// 客户端 profile：按分组可选附加「我是 Claude Code」的请求特征。
//
// 实现见 Task 4；本文件先立接口，让 endpoint.go 的调用点稳定。

// applyProfileHeaders 按 profile 附加 header。
func applyProfileHeaders(req *http.Request, profile string) {
	_ = req
	_ = profile
}

// applyProfileBody 按 profile 往请求体里加字段。
func applyProfileBody(payload map[string]any, profile string) {
	_ = payload
	_ = profile
}
