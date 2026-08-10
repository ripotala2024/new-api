package relay

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
)

// storeModifiedRequestToContext 把最终发往上游的请求体存入 context，供 trace_interceptor 读取。
//
// 入参必须是 jsonData 成型之后的字节流（ModelMapped、system prompt 注入、thinking 参数补全、
// RemoveDisabledFields、ParamOverride 全部生效之后），这样 trace 记录的才是实际发出的内容。
//
// trace 是旁路能力：解析失败时静默跳过，不写 context key，绝不影响主流程。
func storeModifiedRequestToContext(c *gin.Context, jsonData []byte) {
	var modifiedReq map[string]interface{}
	if err := common.Unmarshal(jsonData, &modifiedReq); err != nil {
		return
	}
	common.SetContextKey(c, constant.ContextKeyModifiedRequest, modifiedReq)
}
