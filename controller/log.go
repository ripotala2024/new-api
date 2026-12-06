package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/ipregion"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// logFilterFromQuery reads the log search shared by the log list and the log
// export. Username and channel are read only for administrators.
func logFilterFromQuery(c *gin.Context, admin bool) model.LogFilter {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	// 采用上游的 LogFilter 结构体，但保留我方的 stream_status / ip 两个筛选项
	// （model.LogFilter 需相应保留 StreamStatus / Ip 字段）。
	filter := model.LogFilter{
		Type:              logType,
		StartTimestamp:    startTimestamp,
		EndTimestamp:      endTimestamp,
		ModelName:         c.Query("model_name"),
		TokenName:         c.Query("token_name"),
		Group:             c.Query("group"),
		RequestId:         c.Query("request_id"),
		UpstreamRequestId: c.Query("upstream_request_id"),
		StreamStatus:      c.Query("stream_status"),
	}
	if admin {
		filter.Username = c.Query("username")
		filter.Channel, _ = strconv.Atoi(c.Query("channel"))
		// ip 筛选历来仅管理员可用（旧 GetAllLogs 有 ip 参数，GetUserLogs 没有），
		// 这里保持同样的边界，避免普通用户按 IP 检索他人日志。
		filter.Ip = c.Query("ip")
	}
	return filter
}

// limitLogTimeRange returns the start of a log or dashboard search kept within
// the longest log time range. A missing start reaches back the whole range, and
// time after now does not count toward it.
func limitLogTimeRange(startTimestamp int64, endTimestamp int64) (int64, error) {
	maxRange := operation_setting.GetLogSetting().MaxRangeSeconds()
	end := common.GetTimestamp()
	if endTimestamp != 0 {
		end = min(end, endTimestamp)
	}
	if startTimestamp == 0 {
		return end - maxRange, nil
	}
	if end-startTimestamp > maxRange {
		return 0, common.NewMessage("The time range cannot exceed {{days}} days", map[string]any{"days": maxRange / (24 * 60 * 60)})
	}
	return startTimestamp, nil
}

func GetAllLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	logs, total, err := model.GetAllLogs(logFilterFromQuery(c, true), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		model.FormatAdminLogs(logs)
	} else {
		model.FormatRootLogs(logs)
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUserLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	// 采用上游实现：非管理员受可配置的日志时间窗口限制。
	// stream_status 筛选经由 logFilterFromQuery 保留。
	filter := logFilterFromQuery(c, false)
	if c.GetInt("role") < common.RoleAdminUser {
		startTimestamp, err := limitLogTimeRange(filter.StartTimestamp, filter.EndTimestamp)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		filter.StartTimestamp = startTimestamp
	}
	logs, total, err := model.GetUserLogs(c.GetInt("id"), filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

// GetAllLoginLogs 管理员查询全部登录审计日志（独立 login_logs 表）。
func GetAllLoginLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	loginMethod := c.Query("login_method")
	ip := c.Query("ip")
	logs, total, err := model.GetAllLoginLogs(startTimestamp, endTimestamp, username, loginMethod, ip, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

// GetUserLoginLogs 普通用户查询自己的登录审计日志（独立 login_logs 表）。
func GetUserLoginLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	loginMethod := c.Query("login_method")
	ip := c.Query("ip")
	logs, total, err := model.GetUserLoginLogs(userId, startTimestamp, endTimestamp, loginMethod, ip, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

// ExportAllLogs streams every user's logs matching the search.
func ExportAllLogs(c *gin.Context) {
	exportLogs(c, true)
}

// ExportUserLogs streams the caller's own logs matching the search.
func ExportUserLogs(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser && !operation_setting.GetLogSetting().UserExportEnabled {
		common.ApiErrorT(c, "Log export is disabled")
		return
	}
	exportLogs(c, false)
}

// exportLogs writes one JSON log per line, newest first, and ends with an API
// response object: success with the log count, or the failure. Each user runs
// one export at a time, and every export stays within the longest log time
// range.
func exportLogs(c *gin.Context, all bool) {
	filter := logFilterFromQuery(c, all)
	startTimestamp, err := limitLogTimeRange(filter.StartTimestamp, filter.EndTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	filter.StartTimestamp = startTimestamp

	userId := c.GetInt("id")
	release, ok, err := service.AcquireLogExportLock(userId)
	if err != nil {
		common.SysError(common.LogText("failed to lock log export: %s", err.Error()))
		common.ApiErrorT(c, "Failed to export logs")
		return
	}
	if !ok {
		common.ApiErrorT(c, "Another log export is running. Try again after it finishes.")
		return
	}
	defer release()

	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	count := 0
	writeLog := func(log *model.Log) error {
		line, err := common.Marshal(log)
		if err != nil {
			return err
		}
		if _, err := c.Writer.Write(append(line, '\n')); err != nil {
			return err
		}
		count++
		return nil
	}
	ctx := c.Request.Context()
	if all {
		err = model.StreamAllLogs(ctx, filter, c.GetInt("role"), writeLog)
	} else {
		err = model.StreamUserLogs(ctx, userId, filter, writeLog)
	}
	if ctx.Err() != nil {
		return
	}
	// The status is already sent, so the result object becomes the last line.
	if err != nil {
		common.SysError(common.LogText("failed to export logs: %s", err.Error()))
		common.ApiErrorT(c, "Failed to export logs")
		return
	}
	common.ApiSuccess(c, gin.H{"count": count})
}

// Deprecated: SearchAllLogs 已废弃，前端未使用该接口。
func SearchAllLogs(c *gin.Context) {
	common.ApiErrorT(c, "This API is deprecated")
}

// Deprecated: SearchUserLogs 已废弃，前端未使用该接口。
func SearchUserLogs(c *gin.Context) {
	common.ApiErrorT(c, "This API is deprecated")
}

func GetLogByKey(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenInvalid)
		return
	}
	logs, err := model.GetLogByTokenId(tokenId)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data":    logs,
	})
}

func GetLogsStat(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	streamStatus := c.Query("stream_status")
	stat, err := model.SumUsedQuota(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, "")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota":              stat.Quota,
			"rpm":                stat.Rpm,
			"tpm":                stat.Tpm,
			"use_time_avg":       stat.UseTimeAvg,
			"use_time_min":       stat.UseTimeMin,
			"use_time_max":       stat.UseTimeMax,
			"frt_avg":            stat.FrtAvg,
			"frt_min":            stat.FrtMin,
			"frt_max":            stat.FrtMax,
			"total":              stat.Total,
			"success_count":      stat.SuccessCount,
			"failed_count":       stat.FailedCount,
			"unknown_count":      stat.UnknownCount,
			"stream_error_count": stat.StreamErrorCount,
			"error_codes":        stat.ErrorCodes,
			"use_time_p50":       stat.UseTimeP50,
			"use_time_p95":       stat.UseTimeP95,
			"use_time_p99":       stat.UseTimeP99,
			"frt_p50":            stat.FrtP50,
			"frt_p95":            stat.FrtP95,
			"frt_p99":            stat.FrtP99,
			"use_time_hist":      stat.UseTimeHist,
			"frt_hist":           stat.FrtHist,
		},
	})
	return
}

func GetLogsSelfStat(c *gin.Context) {
	username := c.GetString("username")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	if c.GetInt("role") < common.RoleAdminUser {
		var err error
		if startTimestamp, err = limitLogTimeRange(startTimestamp, endTimestamp); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	streamStatus := c.Query("stream_status")
	quotaNum, err := model.SumUsedQuota(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, tokenName)
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota":              quotaNum.Quota,
			"rpm":                quotaNum.Rpm,
			"tpm":                quotaNum.Tpm,
			"use_time_avg":       quotaNum.UseTimeAvg,
			"use_time_min":       quotaNum.UseTimeMin,
			"use_time_max":       quotaNum.UseTimeMax,
			"frt_avg":            quotaNum.FrtAvg,
			"frt_min":            quotaNum.FrtMin,
			"frt_max":            quotaNum.FrtMax,
			"total":              quotaNum.Total,
			"success_count":      quotaNum.SuccessCount,
			"failed_count":       quotaNum.FailedCount,
			"unknown_count":      quotaNum.UnknownCount,
			"stream_error_count": quotaNum.StreamErrorCount,
			"error_codes":        quotaNum.ErrorCodes,
			"use_time_p50":       quotaNum.UseTimeP50,
			"use_time_p95":       quotaNum.UseTimeP95,
			"use_time_p99":       quotaNum.UseTimeP99,
			"frt_p50":            quotaNum.FrtP50,
			"frt_p95":            quotaNum.FrtP95,
			"frt_p99":            quotaNum.FrtP99,
			"use_time_hist":      quotaNum.UseTimeHist,
			"frt_hist":           quotaNum.FrtHist,
			//"token": tokenNum,
		},
	})
	return
}

// DeleteHistoryLogs is the legacy synchronous log cleanup endpoint (DELETE /api/log/).
// It deletes directly instead of going through the async system task, which the web UI
// uses via POST /api/system-task/log-cleanup.
//
// 原 TODO 写的是「classic 下线后连同路由一起删」，该前提已不成立：ops-site 的
// internal/shell/upstream/client.go DeleteLogs 仍在发 DELETE /api/log/。
// 删除前必须先改掉 ops-site 的调用方，否则跨站日志清理静默失效。
func DeleteHistoryLogs(c *gin.Context) {
	targetTimestamp, _ := strconv.ParseInt(c.Query("target_timestamp"), 10, 64)
	if targetTimestamp == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "target timestamp is required",
		})
		return
	}
	// 上游删除了 model.DeleteOldLog（循环版），只保留单批次的 DeleteOldLogBatch，
	// 并把循环挪进了异步系统任务。本处理器与其路由是我方自有实现，故把循环内联到此处。
	ctx := c.Request.Context()
	if err := model.PrepareBillLogCleanup(ctx, targetTimestamp); err != nil {
		common.ApiError(c, err)
		return
	}
	const deleteBatchSize = 100
	var count int64
	for {
		if err := ctx.Err(); err != nil {
			common.ApiError(c, err)
			return
		}
		rowsAffected, err := model.DeleteOldLogBatch(ctx, targetTimestamp, deleteBatchSize)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		count += rowsAffected
		if rowsAffected < int64(deleteBatchSize) {
			break
		}
	}
	// 登录日志独立存储于 login_logs 表，同步按时间清理，避免无限增长。
	if _, loginErr := model.DeleteOldLoginLogs(ctx, targetTimestamp, deleteBatchSize); loginErr != nil {
		common.SysLog("failed to delete old login logs: " + loginErr.Error())
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
	return
}

// Preserve the package-local helper names used by existing tests and ranking exports.
type logOtherExport = service.LogExportOther

func logTypeToString(t int) string {
	switch t {
	case 1:
		return "充值"
	case 2:
		return "消费"
	case 3:
		return "管理"
	case 4:
		return "系统"
	case 5:
		return "错误"
	case 6:
		return "退款"
	default:
		return "未知"
	}
}

func getExportCurrencyConfig() (symbol string, rate float64, displayType string) {
	displayType = operation_setting.GetQuotaDisplayType()
	symbol = operation_setting.GetCurrencySymbol()
	rate = operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate)
	return
}

func formatAmountForExport(usdAmount float64, symbol string, rate float64, displayType string) string {
	if displayType == operation_setting.QuotaDisplayTypeTokens {
		// TOKENS 模式下返回 quota 单位的等价值
		return fmt.Sprintf("%.2f", usdAmount*common.QuotaPerUnit)
	}
	return fmt.Sprintf("%s%.6f", symbol, usdAmount*rate)
}

func formatGroupRatioForExport(other logOtherExport) string {
	return service.LogExportGroupRatio(other)
}

func formatChannelForExport(log *model.Log) string {
	return service.LogExportChannel(log)
}

func ExportLogsCSV(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	streamStatus := c.Query("stream_status")
	ip := c.Query("ip")

	logs, err := model.GetAllLogsForExport(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, requestId, streamStatus, ip)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=logs_export.csv")
	// Write UTF-8 BOM for Excel compatibility
	_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	writer := csv.NewWriter(c.Writer)
	defer writer.Flush()

	_ = writer.Write(logExportHeader)

	symbol, rate, displayType := getExportCurrencyConfig()

	for _, log := range logs {
		_ = writer.Write(buildLogExportRow(log, symbol, rate, displayType))
	}
}

var logExportHeader = service.LogExportHeader()

func buildLogExportRow(log *model.Log, symbol string, rate float64, displayType string) []string {
	var other service.LogExportOther
	if log.Other != "" {
		_ = common.UnmarshalJsonStr(log.Other, &other)
	}
	return service.LogExportRow(log, other,
		time.Unix(log.CreatedAt, 0).Format("2006-01-02 15:04:05"),
		formatAmountForExport(float64(log.Quota)/common.QuotaPerUnit, symbol, rate, displayType),
		func(amount float64) string { return formatAmountForExport(amount, symbol, rate, displayType) },
	)
}

// fillErrorDetailRegion 就地填充每行的 Region（离线解析，失败降级为空）。
func fillErrorDetailRegion(rows []model.ErrorDetailRow) {
	for i := range rows {
		rows[i].Region = ipregion.Lookup(rows[i].Ip)
	}
}

// GetLogsErrorDetail 管理员维度：某错误码/流异常按 IP 分组的明细。
func GetLogsErrorDetail(c *gin.Context) {
	code := c.Query("code")
	if code == "" {
		common.ApiErrorMsg(c, "缺少错误码参数")
		return
	}
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	rows, err := model.SumErrorDetailByIP(code, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	fillErrorDetailRegion(rows)
	common.ApiSuccess(c, rows)
}

// GetLogsSelfErrorDetail 普通用户维度：强制限定当前用户，忽略 username/channel 入参。
func GetLogsSelfErrorDetail(c *gin.Context) {
	code := c.Query("code")
	if code == "" {
		common.ApiErrorMsg(c, "缺少错误码参数")
		return
	}
	username := c.GetString("username")
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	rows, err := model.SumErrorDetailByIP(code, startTimestamp, endTimestamp, modelName, username, tokenName, 0, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	fillErrorDetailRegion(rows)
	common.ApiSuccess(c, rows)
}

// GetLogsErrorDetailLogs 管理员维度：某 IP 在某错误码/流异常下的逐条错误日志（下钻）。
func GetLogsErrorDetailLogs(c *gin.Context) {
	code := c.Query("code")
	ip := c.Query("ip")
	if code == "" || ip == "" {
		common.ApiErrorMsg(c, "缺少参数")
		return
	}
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	rows, err := model.ListErrorDetailLogs(code, ip, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

// GetLogsSelfErrorDetailLogs 普通用户维度：强制限定当前用户，忽略 username/channel 入参。
func GetLogsSelfErrorDetailLogs(c *gin.Context) {
	code := c.Query("code")
	ip := c.Query("ip")
	if code == "" || ip == "" {
		common.ApiErrorMsg(c, "缺少参数")
		return
	}
	username := c.GetString("username")
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	rows, err := model.ListErrorDetailLogs(code, ip, startTimestamp, endTimestamp, modelName, username, tokenName, 0, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}
