package controller

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// BatchInsertLogs 接收其他站点同步过来的归档日志并幂等写入本站日志库。
//
// 供 ops-site 的日志同步任务调用（需 root 权限）。幂等键为 (site, request_id)：
// 同步侧使用重叠时间窗口重复投递以保证不漏，靠本接口去重，
// 故响应里 skipped > 0 属正常态。
func BatchInsertLogs(c *gin.Context) {
	// 豁免鉴权链路的管理操作兜底审计（finishAdminAudit）。
	//
	// 本接口由同步任务高频自动调用（默认每 60s 一轮，每轮可能多批投递），
	// 逐次入库会让真正的管理操作（改额度/禁渠道）被同步噪音淹没；且审计记录本身是
	// type=3 管理日志，两站互为同步目标时会被对方拉走并再次留痕，自我繁殖。
	//
	// 同步行为通过 ops-site 侧的规则运行状态（last_run_at / synced_total / last_error）
	// 与本接口返回的 inserted/skipped 追溯。
	markAuditLogged(c)

	var req dto.LogBatchRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体解析失败: "+err.Error())
		return
	}
	if len(req.Logs) == 0 {
		common.ApiErrorMsg(c, "logs 不能为空")
		return
	}
	if len(req.Logs) > model.LogBatchMaxSize {
		common.ApiErrorMsg(c, fmt.Sprintf("单次最多 %d 条，当前 %d 条", model.LogBatchMaxSize, len(req.Logs)))
		return
	}

	inserted, skipped, err := model.BatchInsertLogs(req.Logs)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, dto.LogBatchResponse{Inserted: inserted, Skipped: skipped})
}
