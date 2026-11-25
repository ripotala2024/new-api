package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/ipregion"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

func GetAllLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	streamStatus := c.Query("stream_status")
	ip := c.Query("ip")
	logs, total, err := model.GetAllLogs(logType, startTimestamp, endTimestamp, modelName, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), channel, group, requestId, upstreamRequestId, streamStatus, ip)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUserLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	streamStatus := c.Query("stream_status")
	logs, total, err := model.GetUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, upstreamRequestId, streamStatus)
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

// Deprecated: SearchAllLogs 已废弃，前端未使用该接口。
func SearchAllLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

// Deprecated: SearchUserLogs 已废弃，前端未使用该接口。
func SearchUserLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

func GetLogByKey(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		c.JSON(200, gin.H{
			"success": false,
			"message": "无效的令牌",
		})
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
// It deletes directly instead of going through the async system task. It is kept only
// for the classic frontend; the default frontend uses POST /api/system-task/log-cleanup.
// TODO: remove this handler (and its route) once the classic frontend is removed.
func DeleteHistoryLogs(c *gin.Context) {
	targetTimestamp, _ := strconv.ParseInt(c.Query("target_timestamp"), 10, 64)
	if targetTimestamp == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "target timestamp is required",
		})
		return
	}
	count, err := model.DeleteOldLog(c.Request.Context(), targetTimestamp, 100)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
	return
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
