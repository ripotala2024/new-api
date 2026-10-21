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

// logOtherExport 用于解析 other JSON 中导出需要的字段
type logOtherExport struct {
	ModelRatio          float64 `json:"model_ratio"`
	CompletionRatio     float64 `json:"completion_ratio"`
	GroupRatio          float64 `json:"group_ratio"`
	UserGroupRatio      float64 `json:"user_group_ratio"`
	CacheTokens         int     `json:"cache_tokens"`
	CacheRatio          float64 `json:"cache_ratio"`
	CacheCreationTokens int     `json:"cache_creation_tokens"`
	CacheCreationRatio  float64 `json:"cache_creation_ratio"`
	ModelPrice          float64 `json:"model_price"`
	UpstreamModelName   string  `json:"upstream_model_name"`
	Frt                 float64 `json:"frt"`
	Claude              bool    `json:"claude"`
	UsageSemantic       string  `json:"usage_semantic"`
}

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

// formatGroupRatioForExport 返回导出「专属倍率」列的文本，与前端 getGroupRatioText 对齐：
// 优先展示用户分组专属倍率（user_group_ratio），未命中专属时写入侧存哨兵值 -1，
// 此时回退到普通分组倍率（group_ratio）。缺少该 fallback 会导致修改用户分组/标签、
// 使请求走普通分组倍率后，导出该列为空（页面因有同样 fallback 仍能回显）。
func formatGroupRatioForExport(other logOtherExport) string {
	if other.UserGroupRatio > 0 {
		return fmt.Sprintf("%.2f", other.UserGroupRatio)
	}
	if other.GroupRatio > 0 {
		return fmt.Sprintf("%.2f", other.GroupRatio)
	}
	return ""
}

// formatChannelForExport 返回导出「渠道」列的文本，形如 `渠道名(12)`。
// 渠道名由 model.GetAllLogsForExport 回填（渠道已删除时取不到，退化为纯 ID）；
// channel_id 为 0 的充值/管理/系统日志没有渠道，留空。
// 这里只反映真正计费的那个渠道，重试链路（other.admin_info.use_channel）不展开。
func formatChannelForExport(log *model.Log) string {
	if log.ChannelId == 0 {
		return ""
	}
	if log.ChannelName == "" {
		return strconv.Itoa(log.ChannelId)
	}
	return fmt.Sprintf("%s(%d)", log.ChannelName, log.ChannelId)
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

// logExportHeader 是使用日志 CSV 的表头，与 buildLogExportRow 的返回值
// 严格一一对应。两者必须同步修改。
var logExportHeader = []string{
	"时间", "渠道", "用户名", "令牌名称", "分组", "类型",
	"请求模型", "实际模型",
	"输入tokens", "输出tokens", "缓存tokens", "缓存创建tokens",
	"总花费", "输入花费", "输出花费", "缓存读取花费", "缓存创建花费",
	"原价金额",
	"专属倍率",
	"用时(s)", "首字时间(s)", "流式",
	"IP", "请求ID",
}

// buildLogExportRow 组装使用日志 CSV 的一行，字段顺序与 logExportHeader 对应。
// 从 ExportLogsCSV 抽出：该函数同时负责查库、写响应头和遍历，把「一行由哪些
// 字段按什么顺序、什么格式组成」收敛到一处，加列时不必改到无关逻辑。
func buildLogExportRow(log *model.Log, symbol string, rate float64, displayType string) []string {
	// 时间格式化
	timeStr := time.Unix(log.CreatedAt, 0).Format("2006-01-02 15:04:05")

	// 流式
	streamStr := "否"
	if log.IsStream {
		streamStr = "是"
	}

	// 总花费
	totalCostUSD := float64(log.Quota) / common.QuotaPerUnit
	totalCost := formatAmountForExport(totalCostUSD, symbol, rate, displayType)

	// 解析 other JSON
	var other logOtherExport
	if log.Other != "" {
		_ = common.Unmarshal([]byte(log.Other), &other)
	}

	// 缓存 tokens
	cacheTokensStr := strconv.Itoa(other.CacheTokens)
	cacheCreationTokensStr := strconv.Itoa(other.CacheCreationTokens)

	// 四列花费明细
	inputCost := ""
	outputCost := ""
	cacheReadCost := ""
	cacheCreateCost := ""
	// 原价金额：与四列分项花费同源，唯一差别是不乘 groupRatio。
	// 仅倍率计费可分解出分项，按次计费与分层计费保持留空。
	originalCost := ""

	// model_price == -1 表示走倍率计费，此时才能计算分项花费
	if other.ModelPrice < 0 && other.ModelRatio > 0 {
		// 确定生效的 group_ratio
		groupRatio := other.GroupRatio
		if other.UserGroupRatio > 0 {
			groupRatio = other.UserGroupRatio
		}

		basePrice := other.ModelRatio * 2.0 // USD per 1M tokens

		// 输入花费：Claude API 的 prompt_tokens 已不包含缓存 tokens，无需减去
		inputTokens := log.PromptTokens
		isClaudeSemantic := other.Claude || other.UsageSemantic == "anthropic"
		if !isClaudeSemantic {
			inputTokens -= other.CacheTokens
			inputTokens -= other.CacheCreationTokens
		}
		if inputTokens < 0 {
			inputTokens = 0
		}
		inputUSD := float64(inputTokens) / 1_000_000 * basePrice * groupRatio
		inputCost = formatAmountForExport(inputUSD, symbol, rate, displayType)

		// 输出花费
		outputUSD := float64(log.CompletionTokens) / 1_000_000 * basePrice * other.CompletionRatio * groupRatio
		outputCost = formatAmountForExport(outputUSD, symbol, rate, displayType)

		// 缓存读取花费
		if other.CacheTokens > 0 && other.CacheRatio > 0 {
			cacheReadUSD := float64(other.CacheTokens) / 1_000_000 * basePrice * other.CacheRatio * groupRatio
			cacheReadCost = formatAmountForExport(cacheReadUSD, symbol, rate, displayType)
		}

		// 缓存创建花费
		if other.CacheCreationTokens > 0 && other.CacheCreationRatio > 0 {
			cacheCreateUSD := float64(other.CacheCreationTokens) / 1_000_000 * basePrice * other.CacheCreationRatio * groupRatio
			cacheCreateCost = formatAmountForExport(cacheCreateUSD, symbol, rate, displayType)
		}

		// 原价金额：上面四项去掉 groupRatio 后重新累加。页面计费公式把倍率
		// 作为整体乘数附在末尾，去掉它即为倍率前原价。刻意不用「总花费 /
		// 倍率」反推——免费分组 groupRatio 可能为 0，除法非法。
		// inputTokens 必须复用上面的变量，重新推导会在 Claude 语义判断上分叉。
		originalUSD := float64(inputTokens) / 1_000_000 * basePrice
		originalUSD += float64(log.CompletionTokens) / 1_000_000 * basePrice * other.CompletionRatio
		if other.CacheTokens > 0 && other.CacheRatio > 0 {
			originalUSD += float64(other.CacheTokens) / 1_000_000 * basePrice * other.CacheRatio
		}
		if other.CacheCreationTokens > 0 && other.CacheCreationRatio > 0 {
			originalUSD += float64(other.CacheCreationTokens) / 1_000_000 * basePrice * other.CacheCreationRatio
		}
		originalCost = formatAmountForExport(originalUSD, symbol, rate, displayType)
	}

	// 专属倍率：优先专属，未命中回退普通分组倍率（与前端回显一致）
	userGroupRatioStr := formatGroupRatioForExport(other)

	// 首字时间（毫秒→秒）
	frtStr := ""
	if other.Frt > 0 {
		frtStr = fmt.Sprintf("%.2f", other.Frt/1000)
	}

	return []string{
		timeStr,
		formatChannelForExport(log),
		log.Username,
		log.TokenName,
		log.Group,
		logTypeToString(log.Type),
		log.ModelName,
		// 实际模型：为空表示未发生模型映射。不回退填 log.ModelName，
		// 否则「无映射」与「映射到同名模型」在 CSV 里无法区分（页面同样
		// 只在 upstream_model_name 非空时才渲染实际模型标签）。
		other.UpstreamModelName,
		strconv.Itoa(log.PromptTokens),
		strconv.Itoa(log.CompletionTokens),
		cacheTokensStr,
		cacheCreationTokensStr,
		totalCost,
		inputCost,
		outputCost,
		cacheReadCost,
		cacheCreateCost,
		originalCost,
		userGroupRatioStr,
		strconv.Itoa(log.UseTime),
		frtStr,
		streamStr,
		log.Ip,
		log.RequestId,
	}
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
