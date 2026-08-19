package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

// streamErrorOtherPattern 匹配 Other JSON 中的流异常标记。
// stream_status 由 service/log_info_generate.go 写入，异常时形如 {"status":"error",...}。
// common.Marshal（标准库）对 map 的 key 按字母序输出且无空格，故子串稳定，跨 SQLite/MySQL/PG/ClickHouse 用 LIKE 匹配安全。
const streamErrorOtherPattern = `%"status":"error"%`

// applyStreamStatusFilter 在 streamStatus=="error" 时追加流异常过滤。
// column 为带库前缀的 other 列名（如 "logs.other" 或 "other"）。
func applyStreamStatusFilter(tx *gorm.DB, column string, streamStatus string) *gorm.DB {
	if streamStatus != "error" {
		return tx
	}
	return tx.Where(column+" LIKE ?", streamErrorOtherPattern)
}

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
	Site              string `json:"site" gorm:"index;size:64;default:'';index:idx_logs_site_source,priority:1"`
	// SourceId 是跨站归档日志在源站的主键，与 Site 组成幂等键 (site, source_id)。
	// 本站自产日志恒为 0；仅经 POST /api/log/batch 写入的归档日志才有值。
	// 组合索引供批量写入前的去重查询使用（详见 BatchInsertLogs）。
	SourceId int64 `json:"source_id,omitempty" gorm:"default:0;index:idx_logs_site_source,priority:2"`
	// FrtMs 是流式请求首次响应时间（First Response Time, 毫秒）。
	// 物化列，从 Other JSON 中的 frt 字段提取，用于加速百分位统计查询。
	// 仅流式请求（IsStream=true）有值；非流式请求或未记录 frt 时为 NULL。
	FrtMs *float64 `json:"frt_ms,omitempty" gorm:"type:double precision"`
	// IdIsDisplayOnly 标记本次响应里的 Id 是按页重排的展示序号而非真实主键。
	// 日志库为 ClickHouse 时该表无自增主键，列表接口用 assignDisplayLogIds
	// 填充连续序号供前端做 key。跨站同步据此判断能否把 Id 当作幂等键投递：
	// 为 true 时不得投递，否则跨页序号碰撞会让目标站误吞不相关的日志。
	// 仅出现在 API 响应中，不落库（gorm:"-"）。
	IdIsDisplayOnly bool `json:"id_is_display_only,omitempty" gorm:"-"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	if log.Site == "" {
		log.Site = common.SiteName
	}
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

// assignDisplayLogIds 为无自增主键的日志库（ClickHouse）填充按页连续的展示序号，
// 并置 IdIsDisplayOnly 告知调用方该 Id 不是真实主键，不可用作跨站同步的幂等键。
func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
		logs[i].IdIsDisplayOnly = true
	}
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
			// delete(otherMap, "reject_reason")
			delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// buildOpField 构建语言无关的操作描述（写入 Other.op）。
// 前端依据 action(稳定操作标识) + params(结构化参数) 在渲染期用 i18n 本地化展示，
// 因此不在数据库中存储自然语言句子。
func buildOpField(action string, params map[string]interface{}) map[string]interface{} {
	op := map[string]interface{}{
		"action": action,
	}
	if len(params) > 0 {
		op["params"] = params
	}
	return op
}

// RecordLoginLog 记录用户登录成功的审计日志，独立存储于 login_logs 表。
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出/经典前端）；action+params 供前端本地化渲染。
// extra 可携带 login_method、user_agent 等附加信息（普通用户可见）。
func RecordLoginLog(userId int, username string, content string, ip string, action string, params map[string]interface{}, extra map[string]interface{}) {
	other := map[string]interface{}{}
	loginMethod := ""
	for k, v := range extra {
		other[k] = v
		if k == "login_method" {
			if m, ok := v.(string); ok {
				loginMethod = m
			}
		}
	}
	other["op"] = buildOpField(action, params)
	log := &LoginLog{
		UserId:      userId,
		Username:    username,
		CreatedAt:   common.GetTimestamp(),
		LoginMethod: loginMethod,
		Content:     content,
		Ip:          ip,
		Other:       common.MapToJsonStr(other),
	}
	if err := LOG_DB.Create(log).Error; err != nil {
		common.SysLog("failed to record login log: " + err.Error())
	}
}

// RecordOperationAuditLog 记录管理/高危操作审计日志（type=LogTypeManage）。
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（导出/经典前端用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId int, content string, ip string, action string, params map[string]interface{}, adminInfo map[string]interface{}, auditInfo map[string]interface{}) {
	username, _ := GetUsernameById(logUserId, false)
	other := map[string]interface{}{
		"op": buildOpField(action, params),
	}
	if len(adminInfo) > 0 {
		other["admin_info"] = adminInfo
	}
	if len(auditInfo) > 0 {
		other["audit_info"] = auditInfo
	}
	log := &Log{
		UserId:    logUserId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeManage,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record operation audit log: " + err.Error())
	}
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(other)
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
	FrtMs            float64                `json:"frt_ms"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	otherStr := common.MapToJsonStr(params.Other)
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             LogTypeConsume,
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		FrtMs: func() *float64 {
			if params.FrtMs > 0 {
				v := params.FrtMs
				return &v
			}
			return nil
		}(),
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:    userId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			TokenUsed: params.PromptTokens + params.CompletionTokens,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     common.MapToJsonStr(params.Other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, streamStatus string, ip string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		// 登录日志已独立存储于 login_logs 表，统一日志查询不再返回 type=7。
		tx = LOG_DB.Where("logs.type <> ?", LogTypeLogin)
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}
	tx = applyStreamStatusFilter(tx, "logs.other", streamStatus)

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if ip != "" {
		tx = tx.Where("logs.ip = ?", ip)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

func GetAllLogsForExport(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, requestId string, streamStatus string, ip string) (logs []*Log, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		// 登录日志已独立存储于 login_logs 表，导出不再包含 type=7。
		tx = LOG_DB.Where("logs.type <> ?", LogTypeLogin)
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}
	tx = applyStreamStatusFilter(tx, "logs.other", streamStatus)

	if modelName != "" {
		tx = tx.Where("logs.model_name like ?", modelName)
	}
	if username != "" {
		tx = tx.Where("logs.username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if ip != "" {
		tx = tx.Where("logs.ip = ?", ip)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Order("logs.id desc").Find(&logs).Error
	if err != nil {
		return logs, err
	}

	// 填充 channel_name
	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}
	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, streamStatus string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		// 登录日志已独立存储于 login_logs 表，普通用户统一日志查询不再返回 type=7。
		tx = LOG_DB.Where("logs.user_id = ? AND logs.type <> ?", userId, LogTypeLogin)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? AND logs.type = ?", userId, logType)
	}
	tx = applyStreamStatusFilter(tx, "logs.other", streamStatus)

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
	// 用时统计（秒），基于 logs.use_time 列，覆盖筛选范围内的全部消费日志。
	UseTimeAvg float64 `json:"use_time_avg"`
	UseTimeMin int     `json:"use_time_min"`
	UseTimeMax int     `json:"use_time_max"`
	// 首字统计（毫秒），基于 Other JSON 中的 frt 字段，仅覆盖流式且写入了 frt 的日志。
	FrtAvg float64 `json:"frt_avg"`
	FrtMin int     `json:"frt_min"`
	FrtMax int     `json:"frt_max"`
	// 访问次数（全量合算，脱钩 type 下拉筛选，但保留 time/user/model/channel/group 等）：
	// 成功=消费日志(type=2)，失败=错误日志(type=5)，未知=其余全部 type。
	Total        int `json:"total"`
	SuccessCount int `json:"success_count"`
	FailedCount  int `json:"failed_count"`
	UnknownCount int `json:"unknown_count"`
	// 流异常计数：type=2 且 Other.stream_status.status=error（算成功、只计数，不并入 error_codes）。
	StreamErrorCount int `json:"stream_error_count"`
	// 错误码分布：仅错误日志(type=5)，按 Other.status_code 分组计数、降序，取前 N。
	// gorm:"-" 使标量聚合查询 Scan(&stat) 时忽略此切片字段，单独通过 sumErrorCodes 填充。
	ErrorCodes []ErrorCodeStat `json:"error_codes" gorm:"-"`
	// 用时百分位（秒）。PG 原生 percentile_cont；非 PG 降级为 0。
	UseTimeP50 float64 `json:"use_time_p50"`
	UseTimeP95 float64 `json:"use_time_p95"`
	UseTimeP99 float64 `json:"use_time_p99"`
	// 首字百分位（毫秒）。PG 原生 percentile_cont；非 PG 降级为 0。
	FrtP50 float64 `json:"frt_p50"`
	FrtP95 float64 `json:"frt_p95"`
	FrtP99 float64 `json:"frt_p99"`
	// 耗时/首字分布直方图（各桶计数，桶边界见 statHistBucketsSec）。四库通用。
	UseTimeHist []int `json:"use_time_hist" gorm:"-"`
	FrtHist     []int `json:"frt_hist" gorm:"-"`
}

// ErrorCodeStat 错误码分布项：HTTP 状态码 -> 出现次数。
type ErrorCodeStat struct {
	Code  int `json:"code"`
	Count int `json:"count"`
}

// errorCodeTopN 错误码分布最多返回的条目数。
const errorCodeTopN = 5

// statHistUpperBoundsSec 直方图桶的上界（秒，左闭右开）。最后一桶为 [64s, +∞)。
// 桶含义：<1 / 1-2 / 2-4 / 4-8 / 8-16 / 16-32 / 32-64 / ≥64（共 8 桶）。
var statHistUpperBoundsSec = []float64{1, 2, 4, 8, 16, 32, 64}

// buildFrtExprs 构建跨数据库兼容的首字（Other.frt，毫秒）聚合表达式。
// 参照 buildRankingCacheExprs 的方言分支：PostgreSQL / MySQL / 其余（SQLite，
// ClickHouse 同现有约定落入此分支）。仅在 other 非空 JSON 时提取，避免解析报错。
func buildFrtExprs() (avgExpr, minExpr, maxExpr string) {
	// 优先取物化列 frt_ms（已建索引，免 JSON 解析）；该列仅覆盖新写入与已回填的
	// 数据，历史行仍为 NULL，故回退到 Other.frt 提取，保证迁移期间统计不失真。
	valueExpr := fmt.Sprintf(`COALESCE(frt_ms, %s)`, buildFrtExtractExpr())
	avgExpr = fmt.Sprintf(`COALESCE(AVG(%s), 0)`, valueExpr)
	minExpr = fmt.Sprintf(`COALESCE(MIN(%s), 0)`, valueExpr)
	maxExpr = fmt.Sprintf(`COALESCE(MAX(%s), 0)`, valueExpr)
	return
}

// buildFrtExtractExpr 返回带空值 guard 的 Other.frt（毫秒）提取表达式，
// other 为空或 '{}' 时求值为 NULL，避免各库 JSON 解析报错。
func buildFrtExtractExpr() string {
	return fmt.Sprintf(`CASE WHEN other != '' AND other != '{}' THEN %s END`, frtRawExtractExpr())
}

// frtRawExtractExpr 返回跨库的 Other.frt（毫秒）原始提取表达式（不含空值 guard）。
func frtRawExtractExpr() string {
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return `CAST(other::json->>'frt' AS DOUBLE PRECISION)`
	} else if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		return `CAST(JSON_EXTRACT(other, '$.frt') AS DECIMAL(20,3))`
	}
	// SQLite / ClickHouse
	return `CAST(json_extract(other, '$.frt') AS REAL)`
}

// buildStatusCodeExtractExpr 构建跨库的 Other.status_code 提取表达式（整数）。
// 方言分支同 buildFrtExprs；仅在 other 非空 JSON 时提取。
func buildStatusCodeExtractExpr() string {
	var extract string
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		extract = `CAST(other::json->>'status_code' AS INTEGER)`
	} else if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		extract = `CAST(JSON_EXTRACT(other, '$.status_code') AS SIGNED)`
	} else {
		extract = `CAST(json_extract(other, '$.status_code') AS INTEGER)`
	}
	return fmt.Sprintf(`CASE WHEN other != '' AND other != '{}' THEN %s END`, extract)
}

// applyStatScopeFilters 应用访问计数/错误码/百分位共用的筛选：
// 保留 time/user/model/channel/group，但【脱钩】type 与 streamStatus。
func applyStatScopeFilters(tx *gorm.DB, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) (*gorm.DB, error) {
	var err error
	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return nil, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
	}
	return tx, nil
}

// distinctRequestCountExpr 构建“满足 cond 的日志按 request_id 去重”的计数表达式。
// 非空 request_id 用 COUNT(DISTINCT ...) 折叠同一请求的多次重试；空 request_id
// 无法去重（历史/早期失败日志），改为逐条 SUM 计数，避免全部空串被折叠成 1 条。
// COUNT(DISTINCT CASE...) 与 SUM(CASE...) 在 PG/MySQL/SQLite 三库均通用。
func distinctRequestCountExpr(cond string) string {
	return fmt.Sprintf(
		"(COUNT(DISTINCT CASE WHEN (%s) AND request_id <> '' THEN request_id END) "+
			"+ COALESCE(SUM(CASE WHEN (%s) AND (request_id = '' OR request_id IS NULL) THEN 1 ELSE 0 END), 0))",
		cond, cond)
}

// sumVisitCounts 全量合算访问计数（脱钩 type）：成功=type2 / 失败=type5 / 未知=其余。
func sumVisitCounts(stat *Stat, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) error {
	// total/failed 按 request_id 去重：一次客户端请求可能因重试产生多条 type=5
	// 日志（甚至重试后成功，同 request_id 兼有 type=2/5），按行计数会放大真实请求数。
	// request_id 为空的历史/早期失败日志无法去重，逐条计数以免被折叠成 1 条。
	// success 维持按行计数（一次成功仅落一条 type=2，无重复）；total 仅统计
	// API 请求（type 2/5），排除充值/管理等非请求日志。
	// stream_error_count 复用编译期常量 streamErrorOtherPattern，直接内联进 SQL。
	totalDistinct := distinctRequestCountExpr(fmt.Sprintf("type IN (%d, %d)", LogTypeConsume, LogTypeError))
	failedDistinct := distinctRequestCountExpr(fmt.Sprintf("type = %d", LogTypeError))
	q := LOG_DB.Table("logs").Select(fmt.Sprintf(
		"%s total, "+
			"COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0) success_count, "+
			"%s failed_count, "+
			"COALESCE(SUM(CASE WHEN type NOT IN (%d, %d) THEN 1 ELSE 0 END), 0) unknown_count, "+
			"COALESCE(SUM(CASE WHEN type = %d AND other LIKE '%s' THEN 1 ELSE 0 END), 0) stream_error_count",
		totalDistinct, LogTypeConsume, failedDistinct, LogTypeConsume, LogTypeError, LogTypeConsume, streamErrorOtherPattern))
	q, err := applyStatScopeFilters(q, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return err
	}
	var row struct {
		Total            int
		SuccessCount     int
		FailedCount      int
		UnknownCount     int
		StreamErrorCount int
	}
	if err := q.Scan(&row).Error; err != nil {
		return err
	}
	stat.Total = row.Total
	stat.SuccessCount = row.SuccessCount
	stat.FailedCount = row.FailedCount
	stat.UnknownCount = row.UnknownCount
	stat.StreamErrorCount = row.StreamErrorCount
	return nil
}

// sumErrorCodes 错误码分布：仅 type=5，按 Other.status_code 分组降序取前 N。
func sumErrorCodes(startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) ([]ErrorCodeStat, error) {
	codeExpr := buildStatusCodeExtractExpr()
	// 已按 type=5 过滤，分组内按 request_id 去重：折叠同一请求的多次重试失败日志，
	// 空 request_id 逐条计数（与 distinctRequestCountExpr 同口径，cond 恒真即当前分组）。
	countExpr := "COUNT(DISTINCT CASE WHEN request_id <> '' THEN request_id END) " +
		"+ COALESCE(SUM(CASE WHEN request_id = '' OR request_id IS NULL THEN 1 ELSE 0 END), 0)"
	q := LOG_DB.Table("logs").
		Select(fmt.Sprintf("%s AS code, %s AS count", codeExpr, countExpr)).
		Where("type = ?", LogTypeError)
	q, err := applyStatScopeFilters(q, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return nil, err
	}
	// PG 不允许 HAVING 引用 SELECT 别名，需用完整表达式。
	q = q.Group(codeExpr).Having(codeExpr + " IS NOT NULL").Order("count DESC").Limit(errorCodeTopN)
	var rows []ErrorCodeStat
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ErrorDetailRow 错误码明细弹窗按 IP 分组的一行。Region 由 controller 层用 ipregion 填充。
type ErrorDetailRow struct {
	Ip           string `json:"ip"`
	ErrorCount   int    `json:"error_count"`
	SuccessCount int    `json:"success_count"`
	Region       string `json:"region"`
}

// errorDetailTopN 明细弹窗最多返回的 IP 行数。
const errorDetailTopN = 50

// buildErrorDetailCond 构造某错误码（或流异常）的 SQL 匹配条件。
// 只由编译期常量与整数拼接，无用户输入，可安全内联进 SQL（与 sumErrorCodes 风格一致）。
// code 为十进制错误码字符串，或特殊值 "stream_error"。
// 供 SumErrorDetailByIP（聚合）与 ListErrorDetailLogs（下钻）共用，保证两处口径完全一致。
func buildErrorDetailCond(code string) (string, error) {
	if code == "stream_error" {
		return fmt.Sprintf("(type = %d AND other LIKE '%s')", LogTypeConsume, streamErrorOtherPattern), nil
	}
	codeInt, err := strconv.Atoi(code)
	if err != nil {
		return "", errors.New("invalid error code")
	}
	return fmt.Sprintf("(type = %d AND %s = %d)", LogTypeError, buildStatusCodeExtractExpr(), codeInt), nil
}

// SumErrorDetailByIP 按 IP 分组统计某错误码（或流异常）的错误数与该 IP 全部 type=2 成功数，
// 按错误数降序取前 N。code 为十进制错误码字符串，或特殊值 "stream_error"。
func SumErrorDetailByIP(code string, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) ([]ErrorDetailRow, error) {
	errCond, err := buildErrorDetailCond(code)
	if err != nil {
		return nil, err
	}
	errExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0)", errCond)
	successExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0)", LogTypeConsume)

	q := LOG_DB.Table("logs").
		Select(fmt.Sprintf("ip, %s AS error_count, %s AS success_count", errExpr, successExpr))
	q, err = applyStatScopeFilters(q, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return nil, err
	}
	// HAVING 用完整表达式（PG 不允许 HAVING 引用 SELECT 别名）；
	// ORDER BY 用别名 error_count（SQLite/MySQL/PG 的 ORDER BY 均允许引用 SELECT 输出别名）。
	q = q.Group("ip").Having(errExpr + " > 0").Order("error_count DESC").Limit(errorDetailTopN)
	var rows []ErrorDetailRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ErrorDetailLogRow 错误码明细下钻的一行（逐条错误日志的精简视图）。
// 用于在弹窗内展开某 IP 后，按时间线呈现该 IP 在该错误码下的具体错误。
type ErrorDetailLogRow struct {
	Id         int    `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	ModelName  string `json:"model_name"`
	StatusCode int    `json:"status_code"` // 流异常无 status_code，返回 0
	RequestId  string `json:"request_id"`
	ChannelId  int    `json:"channel_id"`
	TokenName  string `json:"token_name"`
	Content    string `json:"content"` // 错误详情（logs.content 列）
}

// errorDetailLogsLimit 下钻单个 IP 最多返回的错误日志条数，防超大 IP 拖垮前端与查询。
const errorDetailLogsLimit = 500

// ListErrorDetailLogs 拉取某 IP 在某错误码（或流异常）下的逐条错误日志，按时间升序。
// errCond 与 SumErrorDetailByIP 共用 buildErrorDetailCond，保证聚合数与下钻数口径一致。
func ListErrorDetailLogs(code, ip string, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) ([]ErrorDetailLogRow, error) {
	if ip == "" {
		return nil, errors.New("missing ip")
	}
	errCond, err := buildErrorDetailCond(code)
	if err != nil {
		return nil, err
	}
	// status_code 提取表达式在流异常场景会返回 NULL，用 COALESCE 归零。
	statusExpr := buildStatusCodeExtractExpr()
	q := LOG_DB.Table("logs").
		Select(fmt.Sprintf(
			"id, created_at, model_name, COALESCE(%s, 0) AS status_code, request_id, channel_id, token_name, content",
			statusExpr)).
		Where("ip = ?", ip).
		Where(errCond)
	q, err = applyStatScopeFilters(q, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return nil, err
	}
	var rows []ErrorDetailLogRow
	if err := q.Order("created_at ASC, id ASC").Limit(errorDetailLogsLimit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// sumPercentiles PG 原生百分位；非 PG 直接跳过（字段保持 0，前端显示占位符）。
func sumPercentiles(stat *Stat, logType int, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string, streamStatus string) error {
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return nil // 非 PG 降级：不计算百分位。
	}
	effType := logType
	if logType == LogTypeUnknown {
		effType = LogTypeConsume
	}
	// 用时百分位（秒）：与 Tag 行 use_time 同口径（受 type 过滤）。
	utQ := LOG_DB.Table("logs").Select(
		"COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY use_time), 0) use_time_p50, "+
			"COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY use_time), 0) use_time_p95, "+
			"COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY use_time), 0) use_time_p99").
		Where("type = ?", effType)
	utQ = applyStreamStatusFilter(utQ, "other", streamStatus)
	var err error
	if utQ, err = applyStatScopeFilters(utQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	var utRow struct {
		UseTimeP50 float64
		UseTimeP95 float64
		UseTimeP99 float64
	}
	if err = utQ.Scan(&utRow).Error; err != nil {
		return err
	}
	stat.UseTimeP50, stat.UseTimeP95, stat.UseTimeP99 = utRow.UseTimeP50, utRow.UseTimeP95, utRow.UseTimeP99
	// 首字百分位（毫秒）：仅流式且有 frt。物化列优先，NULL 时回退 JSON 提取。
	frtValueExpr := fmt.Sprintf(`COALESCE(frt_ms, %s)`, buildFrtExtractExpr())
	frtQ := LOG_DB.Table("logs").Select(fmt.Sprintf(
		"COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY %s), 0) frt_p50, "+
			"COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY %s), 0) frt_p95, "+
			"COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY %s), 0) frt_p99",
		frtValueExpr, frtValueExpr, frtValueExpr)).
		Where("is_stream = ?", true)
	frtQ = applyStreamStatusFilter(frtQ, "other", streamStatus)
	if frtQ, err = applyStatScopeFilters(frtQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	var frtRow struct {
		FrtP50 float64
		FrtP95 float64
		FrtP99 float64
	}
	if err = frtQ.Scan(&frtRow).Error; err != nil {
		return err
	}
	stat.FrtP50, stat.FrtP95, stat.FrtP99 = frtRow.FrtP50, frtRow.FrtP95, frtRow.FrtP99
	return nil
}

// buildHistBucketExprs 基于 valueExpr（秒）生成各桶的 SUM(CASE...) 计数表达式列表。
// 桶边界取自 statHistUpperBoundsSec，最后追加 [maxBound, +∞) 桶。四库通用。
func buildHistBucketExprs(valueExpr string) []string {
	exprs := make([]string, 0, len(statHistUpperBoundsSec)+1)
	var lo float64
	for i, hi := range statHistUpperBoundsSec {
		var cond string
		if i == 0 {
			cond = fmt.Sprintf("%s < %g", valueExpr, hi)
		} else {
			cond = fmt.Sprintf("%s >= %g AND %s < %g", valueExpr, lo, valueExpr, hi)
		}
		exprs = append(exprs, fmt.Sprintf("COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0) b%d", cond, i))
		lo = hi
	}
	last := len(statHistUpperBoundsSec)
	exprs = append(exprs, fmt.Sprintf("COALESCE(SUM(CASE WHEN %s >= %g THEN 1 ELSE 0 END), 0) b%d", valueExpr, lo, last))
	return exprs
}

// scanHistRow 把单行桶计数 Scan 为 []int（列名 b0..bN）。
func scanHistRow(tx *gorm.DB) ([]int, error) {
	n := len(statHistUpperBoundsSec) + 1
	dest := make(map[string]interface{}, n)
	if err := tx.Scan(dest).Error; err != nil {
		return nil, err
	}
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = toInt(dest[fmt.Sprintf("b%d", i)])
	}
	return out, nil
}

// toInt 把 GORM map scan 出的数值（可能是 int64/float64/[]byte）统一转 int。
func toInt(v interface{}) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case []byte:
		n, _ := strconv.Atoi(string(x))
		return n
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// sumLatencyHistograms 计算耗时（use_time 秒）与首字（frt 毫秒→秒）分布直方图。四库通用。
func sumLatencyHistograms(stat *Stat, logType int, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string, streamStatus string) error {
	effType := logType
	if logType == LogTypeUnknown {
		effType = LogTypeConsume
	}
	// 耗时直方图（秒）：与 Tag 行 use_time 同口径（受 type 过滤）。
	utQ := LOG_DB.Table("logs").Select(strings.Join(buildHistBucketExprs("use_time"), ", ")).
		Where("type = ?", effType)
	utQ = applyStreamStatusFilter(utQ, "other", streamStatus)
	var err error
	if utQ, err = applyStatScopeFilters(utQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	if stat.UseTimeHist, err = scanHistRow(utQ); err != nil {
		return err
	}
	// 首字直方图（frt 毫秒 → 秒）：仅流式且写入 frt 的日志。
	// 与 buildFrtExprs 保持同一取值口径：物化列优先，NULL 回退 JSON 提取。
	frtSecExpr := fmt.Sprintf("(COALESCE(frt_ms, %s)) / 1000.0", buildFrtExtractExpr())
	frtQ := LOG_DB.Table("logs").Select(strings.Join(buildHistBucketExprs(frtSecExpr), ", ")).
		Where("is_stream = ?", true)
	frtQ = applyStreamStatusFilter(frtQ, "other", streamStatus)
	if frtQ, err = applyStatScopeFilters(frtQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	if stat.FrtHist, err = scanHistRow(frtQ); err != nil {
		return err
	}
	return nil
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, streamStatus string) (stat Stat, err error) {
	// 主查询：消耗额度 + 用时(秒)平均/最小/最大。用时基于独立列 use_time，四库通用。
	tx := LOG_DB.Table("logs").Select(
		"COALESCE(sum(quota), 0) quota, " +
			"COALESCE(AVG(use_time), 0) use_time_avg, " +
			"COALESCE(MIN(use_time), 0) use_time_min, " +
			"COALESCE(MAX(use_time), 0) use_time_max")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := LOG_DB.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	// 首字(frt，毫秒)统计：仅流式且写入 frt 的日志，故用独立查询附加 is_stream 过滤。
	frtAvgExpr, frtMinExpr, frtMaxExpr := buildFrtExprs()
	frtQuery := LOG_DB.Table("logs").Select(fmt.Sprintf(
		"%s frt_avg, %s frt_min, %s frt_max", frtAvgExpr, frtMinExpr, frtMaxExpr)).
		Where("is_stream = ?", true)

	tx = applyStreamStatusFilter(tx, "other", streamStatus)
	rpmTpmQuery = applyStreamStatusFilter(rpmTpmQuery, "other", streamStatus)
	frtQuery = applyStreamStatusFilter(frtQuery, "other", streamStatus)

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if frtQuery, err = applyExplicitLogTextFilter(frtQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
		frtQuery = frtQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
		frtQuery = frtQuery.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
		frtQuery = frtQuery.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if frtQuery, err = applyExplicitLogTextFilter(frtQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
		frtQuery = frtQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
		frtQuery = frtQuery.Where(logGroupCol+" = ?", group)
	}

	if logType == LogTypeUnknown {
		tx = tx.Where("type = ?", LogTypeConsume)
		rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)
		frtQuery = frtQuery.Where("type = ?", LogTypeConsume)
	} else {
		tx = tx.Where("type = ?", logType)
		rpmTpmQuery = rpmTpmQuery.Where("type = ?", logType)
		frtQuery = frtQuery.Where("type = ?", logType)
	}

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	if err := frtQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query frt stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}

	// 访问次数（全量合算，脱钩 type/streamStatus）。
	if err := sumVisitCounts(&stat, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		common.SysError("failed to query visit counts: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	// 错误码分布（type=5）。
	if codes, err := sumErrorCodes(startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		common.SysError("failed to query error codes: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	} else {
		stat.ErrorCodes = codes
	}
	// 百分位（PG-only，非 PG 降级为 0）。
	if err := sumPercentiles(&stat, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus); err != nil {
		common.SysError("failed to query percentiles: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	// 耗时/首字分布直方图（四库通用）。
	if err := sumLatencyHistograms(&stat, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus); err != nil {
		common.SysError("failed to query latency histograms: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}

	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

func DeleteOldLog(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}

	var total int64 = 0

	for {
		if nil != ctx.Err() {
			return total, ctx.Err()
		}

		rowsAffected, err := DeleteOldLogBatch(ctx, targetTimestamp, limit)
		if nil != err {
			return total, err
		}

		total += rowsAffected

		if rowsAffected < int64(limit) {
			break
		}
	}

	// 登录日志独立存储于 login_logs 表，同步按时间清理，避免无限增长。
	if _, loginErr := DeleteOldLoginLogs(ctx, targetTimestamp, limit); loginErr != nil {
		common.SysLog("failed to delete old login logs: " + loginErr.Error())
	}

	return total, nil
}
