package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// streamErrorCond 流异常判定的统一条件：只认物化列 stream_error = true。
//
// 不回退 other LIKE '%"status":"error"%'。回退分支会让查询无法走
// idx_logs_stream_error_created，被迫全表扫描并对每行求值宽列 other 上的 LIKE。
// 回填完成后 stream_error IS NULL 的语义即「本行无流状态可判定」（非流式请求、
// 非消费日志、缺 stream_status），本就不该计入流异常，无需再 LIKE 扫一遍。
// 取值口径由 StreamErrorFromOther 单点定义，写入路径（自产 / 跨站归档 / 历史回填）
// 均与之对齐，故物化列是唯一可信来源。
// 三库通用：布尔比较走 GORM 参数绑定，规避 PG 的 true/false 与 MySQL 的 1/0 差异。
const streamErrorCond = "stream_error = ?"

// applyStreamErrorCond 追加流异常判定条件，绑定 streamErrorCond 所需的参数。
func applyStreamErrorCond(tx *gorm.DB) *gorm.DB {
	return tx.Where(streamErrorCond, true)
}

// applyStreamStatusFilter 在 streamStatus=="error" 时追加流异常过滤。
// column 为带库前缀的 other 列名（如 "logs.other" 或 "other"），仅用于推导物化列
// 的同名前缀——多表查询下 stream_error 不带前缀会歧义。
// 与 streamErrorCond 同口径：只认物化列。
func applyStreamStatusFilter(tx *gorm.DB, column string, streamStatus string) *gorm.DB {
	if streamStatus != "error" {
		return tx
	}
	streamErrorColumn := "stream_error"
	if prefix := strings.TrimSuffix(column, "other"); prefix != column {
		streamErrorColumn = prefix + "stream_error"
	}
	return tx.Where(streamErrorColumn+" = ?", true)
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
	Id                  int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId              int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type;index:idx_logs_backfill_created,priority:2"`
	Type                int    `json:"type" gorm:"index:idx_created_at_type"`
	Content             string `json:"content"`
	Username            string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName           string `json:"token_name" gorm:"index;default:''"`
	ModelName           string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota               int    `json:"quota" gorm:"default:0"`
	PromptTokens        int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens    int    `json:"completion_tokens" gorm:"default:0"`
	UseTime             int    `json:"use_time" gorm:"default:0"`
	IsStream            bool   `json:"is_stream"`
	ChannelId           int    `json:"channel" gorm:"index"`
	ChannelName         string `json:"channel_name" gorm:"->"`
	TokenId             int    `json:"token_id" gorm:"default:0;index"`
	Group               string `json:"group" gorm:"index"`
	Ip                  string `json:"ip" gorm:"index;default:''"`
	RequestId           string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId   string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other               string `json:"other"`
	UsageBackfillStatus string `json:"usage_backfill_status,omitempty" gorm:"type:varchar(16);default:'';index:idx_logs_backfill_created,priority:1"`
	Site                string `json:"site" gorm:"index;size:64;default:'';index:idx_logs_site_source,priority:1"`
	// SourceId 是跨站归档日志在源站的主键，与 Site 组成幂等键 (site, source_id)。
	// 本站自产日志恒为 0；仅经 POST /api/log/batch 写入的归档日志才有值。
	// 组合索引供批量写入前的去重查询使用（详见 BatchInsertLogs）。
	SourceId int64 `json:"source_id,omitempty" gorm:"default:0;index:idx_logs_site_source,priority:2"`
	// FrtMs 是流式请求首次响应时间（First Response Time, 毫秒）。
	// 物化列，从 Other JSON 中的 frt 字段提取，用于加速百分位统计查询。
	// 仅在测到真实首字时有值：非流式请求、未记录 frt、以及上游用于标记
	// 「断流未测到首字」的哨兵值（frt<=0，实际取 -1000）一律为 NULL，
	// 使其被首字统计以 frt_ms IS NOT NULL 排除，不污染分位数。
	FrtMs *float64 `json:"frt_ms,omitempty" gorm:"type:double precision"`
	// StreamError 标记流式请求是否发生流异常（扫描器中断、上游断流等）。
	// 物化列，从 Other JSON 中的 stream_status.status 提取，用于加速流异常统计。
	// 仅 type=2 且 is_stream=true 时有值；非流式、非消费日志、或未记录流状态的行为 NULL。
	// 流异常统计以 stream_error IS NOT NULL 过滤，避免 other LIKE '%"status":"error"%' 全表扫描。
	StreamError *bool `json:"stream_error,omitempty" gorm:"type:boolean"`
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

func UsageBackfillStatusFromOther(raw string) string {
	var other struct {
		AdminInfo struct {
			UsageBackfill struct {
				Status string `json:"status"`
			} `json:"usage_backfill"`
		} `json:"admin_info"`
	}
	if common.UnmarshalJsonStr(raw, &other) != nil {
		return ""
	}
	switch other.AdminInfo.UsageBackfill.Status {
	case "success", "failed", "skipped", "not_needed", "warning":
		return other.AdminInfo.UsageBackfill.Status
	default:
		return ""
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	log.UsageBackfillStatus = UsageBackfillStatusFromOther(log.Other)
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
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityUser)
	}
	assignDisplayLogIds(logs, startIdx)
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
func FormatAdminLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
	}
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics.
func FormatRootLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityRoot)
	}
}

// localLogRows scopes private log views to the site's own identities. Historical
// rows predate site/source_id and have an empty or NULL marker.
func localLogRows(db *gorm.DB) *gorm.DB {
	return db.Where(localLogIdentityPredicate("logs."), common.SiteName)
}

func localLogIdentityPredicate(prefix string) string {
	site := prefix + "site"
	if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		// Site identifiers are case-sensitive even in a case-insensitive schema.
		site = "CAST(" + site + " AS BINARY)"
	}
	return "(" + prefix + "source_id = 0 OR " + prefix + "source_id IS NULL) AND (" +
		site + " = '' OR " + prefix + "site IS NULL OR " + site + " = ?)"
}

func GetLogByTokenId(tokenId, userId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = localLogRows(LOG_DB.Model(&Log{})).Where("logs.token_id = ? AND logs.user_id = ?", tokenId, userId).
		Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content *common.Message) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   other.setContent([]*common.Message{content}),
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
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
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError(common.LogText("failed to encode log admin info: %s", err.Error()))
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLoginLog writes new login events to the independent audit table.
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// other 包含 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

func RecordTopupLog(userId int, content *common.Message, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   other.setContent([]*common.Message{content}),
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record topup log: %s", err.Error()))
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther) {
	logger.LogInfo(c, common.LogText("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := other.JSONString()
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
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int               `json:"channel_id"`
	PromptTokens     int               `json:"prompt_tokens"`
	CompletionTokens int               `json:"completion_tokens"`
	ModelName        string            `json:"model_name"`
	TokenName        string            `json:"token_name"`
	Quota            int               `json:"quota"`
	Content          []*common.Message `json:"content"`
	TokenId          int               `json:"token_id"`
	UseTimeSeconds   int               `json:"use_time_seconds"`
	IsStream         bool              `json:"is_stream"`
	Group            string            `json:"group"`
	Other            *LogOther         `json:"other"`
	// FrtMs 为我方字段：流式首字延迟（毫秒），落在 Log.FrtMs 列上。
	FrtMs float64 `json:"frt_ms"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	// Request plugin report hooks read what the request settled, whether or
	// not consume logs are kept.
	common.SetContextKey(c, constant.ContextKeyConsumeLog, &params)
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, common.LogText("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	other := params.Other
	content := other.setContent(params.Content)
	otherStr := other.JSONString()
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
		Content:          content,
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
		// 从已序列化的 otherStr 派生，与归档/回填共用同一口径，见 StreamErrorFromOther。
		StreamError: StreamErrorFromOther(otherStr),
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
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
	if common.DataExportEnabled {
		var cacheReadTokens, cacheCreationTokens int
		if other != nil {
			cacheReadTokens, _ = other.public["cache_tokens"].(int)
			// The settlement path already normalizes the cache creation total.
			// Do not add the 5m/1h breakdown again or infer tokens from prices.
			cacheCreationTokens, _ = other.public["cache_write_tokens"].(int)
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:              userId,
			Username:            username,
			ModelName:           params.ModelName,
			Quota:               params.Quota,
			CreatedAt:           createdAt,
			TokenUsed:           params.PromptTokens + params.CompletionTokens,
			CacheReadTokens:     int64(cacheReadTokens),
			CacheCreationTokens: int64(cacheCreationTokens),
			UseGroup:            params.Group,
			TokenID:             params.TokenId,
			ChannelID:           params.ChannelId,
			NodeName:            common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId           int
	LogType          int
	Content          []*common.Message
	ChannelId        int
	ModelName        string
	Quota            int
	PromptTokens     int
	CompletionTokens int
	TokenId          int
	Group            string
	Other            *LogOther
	NodeName         string // 任务发起节点；为空时回退当前节点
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
	other := params.Other
	log := &Log{
		UserId:           params.UserId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             params.LogType,
		Content:          other.setContent(params.Content),
		TokenName:        tokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		Group:            params.Group,
		Other:            other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record task billing log: %s", err.Error()))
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

// LogFilter is the usage-log search shared by the log list and the log export.
// Username and Channel are administrator filters.
type LogFilter struct {
	Type              int
	StartTimestamp    int64
	EndTimestamp      int64
	ModelName         string
	Username          string
	TokenName         string
	Channel           int
	Group             string
	RequestId         string
	UpstreamRequestId string
	// 以下两项为我方筛选能力，上游 LogFilter 无：
	//   StreamStatus=="error" 时按 other 里的流异常标记过滤
	//   Ip 仅管理员可用（见 controller.logFilterFromQuery）
	StreamStatus string
	Ip           string
}

func (f LogFilter) apply(tx *gorm.DB) (*gorm.DB, error) {
	var err error
	if f.Type != LogTypeUnknown {
		tx = tx.Where("logs.type = ?", f.Type)
	} else {
		// 保留我方语义：登录日志已独立存储，不类型筛选时也不应混进统一日志列表。
		tx = tx.Where("logs.type <> ?", LogTypeLogin)
	}
	tx = applyStreamStatusFilter(tx, "logs.other", f.StreamStatus)
	if f.Ip != "" {
		tx = tx.Where("logs.ip = ?", f.Ip)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", f.ModelName); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", f.Username); err != nil {
		return nil, err
	}
	if f.TokenName != "" {
		tx = tx.Where("logs.token_name = ?", f.TokenName)
	}
	if f.RequestId != "" {
		tx = tx.Where("logs.request_id = ?", f.RequestId)
	}
	if f.UpstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", f.UpstreamRequestId)
	}
	if f.StartTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", f.StartTimestamp)
	}
	if f.EndTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", f.EndTimestamp)
	}
	if f.Channel != 0 {
		tx = tx.Where("logs.channel_id = ?", f.Channel)
	}
	if f.Group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", f.Group)
	}
	return tx, nil
}

func GetAllLogs(filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB)
	if err != nil {
		return nil, 0, err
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
	// Match the list and NDJSON filters: '_' is literal unless the explicit
	// wildcard syntax is used, and username supports the same '%' searches.
	filter := LogFilter{Type: logType, StartTimestamp: startTimestamp, EndTimestamp: endTimestamp,
		ModelName: modelName, Username: username, TokenName: tokenName, Channel: channel,
		Group: group, RequestId: requestId, StreamStatus: streamStatus, Ip: ip}
	tx, err := filter.apply(LOG_DB)
	if err != nil {
		return nil, err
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

func GetUserLogs(userId int, filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(localLogRows(LOG_DB).Where("logs.user_id = ?", userId))
	if err != nil {
		return nil, 0, err
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError(common.LogText("failed to count user logs: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to query logs")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError(common.LogText("failed to search user logs: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to query logs")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

// StreamAllLogs calls fn with each log matching filter, newest first, as an
// administrator with role sees it. Rows are read one at a time, so an export
// never holds the whole result in memory.
func StreamAllLogs(ctx context.Context, filter LogFilter, role int, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx))
	if err != nil {
		return err
	}
	visibility := logOtherVisibilityAdmin
	if role >= common.RoleRootUser {
		visibility = logOtherVisibilityRoot
	}
	channelNames := make(map[int]string)
	// Uncached lookups must finish before the log cursor occupies a connection.
	// The primary and log databases can share a pool with only one connection.
	readFromCache := common.MemoryCacheEnabled
	if !readFromCache {
		var channels []struct {
			ID   int
			Name string
		}
		if err := DB.WithContext(ctx).Model(&Channel{}).Select("id", "name").Find(&channels).Error; err == nil {
			for _, channel := range channels {
				channelNames[channel.ID] = channel.Name
			}
		}
	}
	return streamLogs(tx, "logs.created_at desc, logs.id desc", func(log *Log) error {
		if log.ChannelId != 0 {
			name, ok := channelNames[log.ChannelId]
			if !ok && readFromCache {
				if channel, err := CacheGetChannel(log.ChannelId); err == nil {
					name = channel.Name
				}
				channelNames[log.ChannelId] = name
			}
			log.ChannelName = name
		}
		log.Other = formatLogOtherJSON(log.Other, visibility)
		return fn(log)
	})
}

// StreamUserLogs is StreamAllLogs for one user's own logs, shaped like the
// user log list.
func StreamUserLogs(ctx context.Context, userId int, filter LogFilter, fn func(*Log) error) error {
	tx, err := filter.apply(localLogRows(LOG_DB.WithContext(ctx)).Where("logs.user_id = ?", userId))
	if err != nil {
		return err
	}
	count := 0
	return streamLogs(tx, "logs.id desc", func(log *Log) error {
		count++
		log.Id = count
		log.IdIsDisplayOnly = true
		log.ChannelName = ""
		log.Other = formatLogOtherJSON(log.Other, logOtherVisibilityUser)
		return fn(log)
	})
}

func streamLogs(tx *gorm.DB, order string, fn func(*Log) error) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	rows, err := tx.Model(&Log{}).Order(order).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var log Log
		if err := LOG_DB.ScanRows(rows, &log); err != nil {
			return err
		}
		if err := fn(&log); err != nil {
			return err
		}
	}
	return rows.Err()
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

// buildFrtExprs 构建首字（毫秒）聚合表达式，取值一律走物化列 frt_ms。
//
// 不再回退 Other.frt 提取：回退表达式 COALESCE(frt_ms, CAST(other::json->>...)) 引用了
// other 列，使查询无法走 (created_at, frt_ms) 上的 Index Only Scan，被迫回表读整行
// （566 字节/行 vs 8 字节），实测单条聚合从 0.5s 退化到 3s。
// 未写入 frt_ms 的行由调用方以 frt_ms IS NOT NULL 排除，见 frtMsPresentCond。
func buildFrtExprs() (avgExpr, minExpr, maxExpr string) {
	avgExpr = `COALESCE(AVG(frt_ms), 0)`
	minExpr = `COALESCE(MIN(frt_ms), 0)`
	maxExpr = `COALESCE(MAX(frt_ms), 0)`
	return
}

// frtMsPresentCond 是首字统计的样本过滤条件。
//
// frt_ms 为 NULL 的两类行都不应参与首字统计：非流式请求本无首字概念；
// 流式但未测到首字（断流/客户端提前断开，上游以 frt=-1000 标记）不是真实延迟观测值，
// 计入会把低分位拉成负数。
const frtMsPresentCond = "frt_ms IS NOT NULL"

// buildStatusCodeExtractExpr 构建跨库的 Other.status_code 提取表达式（整数）。
// 仅在 other 非空 JSON 时提取，避免各库 JSON 解析报错。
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

// logStatisticsQuery uses the authenticated user's numeric identity and
// local rows for self-service requests. Administrators can query archives.
func logStatisticsQuery(owner []int) *gorm.DB {
	query := LOG_DB.Table("logs")
	if len(owner) == 0 {
		return query
	}
	return localLogRows(query).Where("logs.user_id = ? AND logs.user_id > 0", owner[0])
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
	modelName, username, tokenName string, channel int, group string, owner ...int) error {
	// total/failed 按 request_id 去重：一次客户端请求可能因重试产生多条 type=5
	// 日志（甚至重试后成功，同 request_id 兼有 type=2/5），按行计数会放大真实请求数。
	// request_id 为空的历史/早期失败日志无法去重，逐条计数以免被折叠成 1 条。
	// success 维持按行计数（一次成功仅落一条 type=2，无重复）；total 仅统计
	// API 请求（type 2/5），排除充值/管理等非请求日志。
	//
	// 这里刻意拆成三条查询而不是一条聚合：单条聚合的 WHERE 无法收窄 type，必须扫全表；
	// 拆开后每条各自能把扫描范围压到最小——主查询只扫 type IN (2,5)（约占全表 15%），
	// 流异常只扫 type=2 且 is_stream 且 stream_error（走部分索引
	// idx_logs_stream_error_created），unknown 只做不取宽列的 COUNT。
	// 各项计数与原单条聚合一致。
	totalDistinct := distinctRequestCountExpr(fmt.Sprintf("type IN (%d, %d)", LogTypeConsume, LogTypeError))
	failedDistinct := distinctRequestCountExpr(fmt.Sprintf("type = %d", LogTypeError))
	requestTypes := []int{LogTypeConsume, LogTypeError}

	mainQuery := logStatisticsQuery(owner).
		Select(fmt.Sprintf(
			"%s total, "+
				"COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0) success_count, "+
				"%s failed_count",
			totalDistinct, LogTypeConsume, failedDistinct)).
		Where("type IN ?", requestTypes)
	mainQuery, err := applyStatScopeFilters(mainQuery, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return err
	}
	var row struct {
		Total        int
		SuccessCount int
		FailedCount  int
	}
	if err := mainQuery.Scan(&row).Error; err != nil {
		return err
	}

	streamErrorQuery := applyStreamErrorCond(logStatisticsQuery(owner).
		Where("type = ?", LogTypeConsume).
		Where("is_stream = ?", true))
	streamErrorQuery, err = applyStatScopeFilters(streamErrorQuery, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return err
	}
	var streamErrorCount int64
	if err := streamErrorQuery.Count(&streamErrorCount).Error; err != nil {
		return err
	}

	unknownQuery := logStatisticsQuery(owner).Where("type NOT IN ?", requestTypes)
	unknownQuery, err = applyStatScopeFilters(unknownQuery, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return err
	}
	var unknownCount int64
	if err := unknownQuery.Count(&unknownCount).Error; err != nil {
		return err
	}

	stat.Total = row.Total
	stat.SuccessCount = row.SuccessCount
	stat.FailedCount = row.FailedCount
	stat.UnknownCount = int(unknownCount)
	stat.StreamErrorCount = int(streamErrorCount)
	return nil
}

// sumErrorCodes 错误码分布：仅 type=5，按 Other.status_code 分组降序取前 N。
func sumErrorCodes(startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string, owner ...int) ([]ErrorCodeStat, error) {
	codeExpr := buildStatusCodeExtractExpr()
	// 已按 type=5 过滤，分组内按 request_id 去重：折叠同一请求的多次重试失败日志，
	// 空 request_id 逐条计数（与 distinctRequestCountExpr 同口径，cond 恒真即当前分组）。
	countExpr := "COUNT(DISTINCT CASE WHEN request_id <> '' THEN request_id END) " +
		"+ COALESCE(SUM(CASE WHEN request_id = '' OR request_id IS NULL THEN 1 ELSE 0 END), 0)"
	q := logStatisticsQuery(owner).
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
//
// 流异常与 streamErrorCond 同口径：只认物化列，不回退 other LIKE，否则明细页
// 会比 stat 卡片的 stream_error_count 多出未回填行。此处条件被内联进 SELECT/HAVING，
// 无法用 GORM 参数绑定布尔值，故直接把布尔列当条件用——PG/MySQL/SQLite/ClickHouse
// 均支持，且避免 PG 的 true/false 与 MySQL 的 1/0 字面量差异。
func buildErrorDetailCond(code string) (string, error) {
	if code == "stream_error" {
		return fmt.Sprintf("(type = %d AND stream_error)", LogTypeConsume), nil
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
	modelName, username, tokenName string, channel int, group string, owner ...int) ([]ErrorDetailRow, error) {
	errCond, err := buildErrorDetailCond(code)
	if err != nil {
		return nil, err
	}
	errExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0)", errCond)
	successExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0)", LogTypeConsume)

	q := logStatisticsQuery(owner).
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
	modelName, username, tokenName string, channel int, group string, owner ...int) ([]ErrorDetailLogRow, error) {
	if ip == "" {
		return nil, errors.New("missing ip")
	}
	errCond, err := buildErrorDetailCond(code)
	if err != nil {
		return nil, err
	}
	// status_code 提取表达式在流异常场景会返回 NULL，用 COALESCE 归零。
	statusExpr := buildStatusCodeExtractExpr()
	q := logStatisticsQuery(owner).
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
	modelName, username, tokenName string, channel int, group string, streamStatus string, owner ...int) error {
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return nil // 非 PG 降级：不计算百分位。
	}
	effType := logType
	if logType == LogTypeUnknown {
		effType = LogTypeConsume
	}
	// 用时百分位（秒）：与 Tag 行 use_time 同口径（受 type 过滤）。
	utQ := logStatisticsQuery(owner).Select(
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
	// 首字百分位（毫秒）：仅流式且写入了 frt_ms 的行。
	// is_stream 与 frt_ms IS NOT NULL 同时给出，与部分索引
	// idx_logs_frt_created (created_at, frt_ms) WHERE is_stream AND frt_ms IS NOT NULL 对齐。
	frtQ := logStatisticsQuery(owner).Select(
		"COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY frt_ms), 0) frt_p50, "+
			"COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY frt_ms), 0) frt_p95, "+
			"COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY frt_ms), 0) frt_p99").
		Where("is_stream = ?", true).
		Where(frtMsPresentCond)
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
	modelName, username, tokenName string, channel int, group string, streamStatus string, owner ...int) error {
	effType := logType
	if logType == LogTypeUnknown {
		effType = LogTypeConsume
	}
	// 耗时直方图（秒）：与 Tag 行 use_time 同口径（受 type 过滤）。
	utQ := logStatisticsQuery(owner).Select(strings.Join(buildHistBucketExprs("use_time"), ", ")).
		Where("type = ?", effType)
	utQ = applyStreamStatusFilter(utQ, "other", streamStatus)
	var err error
	if utQ, err = applyStatScopeFilters(utQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	if stat.UseTimeHist, err = scanHistRow(utQ); err != nil {
		return err
	}
	// 首字直方图（frt 毫秒 → 秒）：仅流式且写入了 frt_ms 的行。
	// 与 buildFrtExprs 保持同一取值口径：只认物化列。
	frtQ := logStatisticsQuery(owner).Select(strings.Join(buildHistBucketExprs("frt_ms / 1000.0"), ", ")).
		Where("is_stream = ?", true).
		Where(frtMsPresentCond)
	frtQ = applyStreamStatusFilter(frtQ, "other", streamStatus)
	if frtQ, err = applyStatScopeFilters(frtQ, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return err
	}
	if stat.FrtHist, err = scanHistRow(frtQ); err != nil {
		return err
	}
	return nil
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, streamStatus string, owner ...int) (stat Stat, err error) {
	// 主查询：消耗额度 + 用时(秒)平均/最小/最大。用时基于独立列 use_time，四库通用。
	tx := logStatisticsQuery(owner).Select(
		"COALESCE(sum(quota), 0) quota, " +
			"COALESCE(AVG(use_time), 0) use_time_avg, " +
			"COALESCE(MIN(use_time), 0) use_time_min, " +
			"COALESCE(MAX(use_time), 0) use_time_max")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := logStatisticsQuery(owner).Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	// 首字(frt，毫秒)统计：仅流式且写入 frt_ms 的日志，故用独立查询附加过滤。
	frtAvgExpr, frtMinExpr, frtMaxExpr := buildFrtExprs()
	frtQuery := logStatisticsQuery(owner).Select(fmt.Sprintf(
		"%s frt_avg, %s frt_min, %s frt_max", frtAvgExpr, frtMinExpr, frtMaxExpr)).
		Where("is_stream = ?", true).
		Where(frtMsPresentCond)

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

	// 各组聚合互不依赖，但在百万行量级的 logs 上每组都要几秒，串行执行会把接口拖到
	// 20s+。并行下发交给数据库并发扫描，接口耗时收敛到最慢的那一组。
	// 每个分组写入 stat 的互不重叠字段，故无需额外加锁。
	var (
		quotaStat  Stat // sum(quota) + use_time 平均/极值
		rpmTpmStat Stat
		frtStat    Stat // frt 平均/极值
		visitStat  Stat // total/success/failed/unknown/stream_error
		pctStat    Stat // 百分位（PG-only）
		histStat   Stat // 耗时/首字直方图
		errorCodes []ErrorCodeStat
	)
	g := new(errgroup.Group)
	g.Go(func() error {
		if err := tx.Scan(&quotaStat).Error; err != nil {
			common.SysError("failed to query log stat: " + err.Error())
			return err
		}
		return nil
	})
	g.Go(func() error {
		if err := rpmTpmQuery.Scan(&rpmTpmStat).Error; err != nil {
			common.SysError("failed to query rpm/tpm stat: " + err.Error())
			return err
		}
		return nil
	})
	g.Go(func() error {
		if err := frtQuery.Scan(&frtStat).Error; err != nil {
			common.SysError("failed to query frt stat: " + err.Error())
			return err
		}
		return nil
	})
	// 访问次数（全量合算，脱钩 type/streamStatus）。
	g.Go(func() error {
		if err := sumVisitCounts(&visitStat, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, owner...); err != nil {
			common.SysError("failed to query visit counts: " + err.Error())
			return err
		}
		return nil
	})
	// 错误码分布（type=5）。
	g.Go(func() error {
		codes, err := sumErrorCodes(startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, owner...)
		if err != nil {
			common.SysError("failed to query error codes: " + err.Error())
			return err
		}
		errorCodes = codes
		return nil
	})
	// 百分位（PG-only，非 PG 降级为 0）。
	g.Go(func() error {
		if err := sumPercentiles(&pctStat, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus, owner...); err != nil {
			common.SysError("failed to query percentiles: " + err.Error())
			return err
		}
		return nil
	})
	// 耗时/首字分布直方图（四库通用）。
	g.Go(func() error {
		if err := sumLatencyHistograms(&histStat, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, streamStatus, owner...); err != nil {
			common.SysError("failed to query latency histograms: " + err.Error())
			return err
		}
		return nil
	})
	if err := g.Wait(); err != nil {
		return stat, errors.New("查询统计数据失败")
	}
	// 注：rpm/tpm 已由上面并行组的 rpmTpmStat 取回（见下方赋值），
	// 不再像上游那样在此处串行再查一次。
	stat.Quota = quotaStat.Quota
	stat.UseTimeAvg = quotaStat.UseTimeAvg
	stat.UseTimeMin = quotaStat.UseTimeMin
	stat.UseTimeMax = quotaStat.UseTimeMax
	stat.Rpm = rpmTpmStat.Rpm
	stat.Tpm = rpmTpmStat.Tpm
	stat.FrtAvg = frtStat.FrtAvg
	stat.FrtMin = frtStat.FrtMin
	stat.FrtMax = frtStat.FrtMax
	stat.Total = visitStat.Total
	stat.SuccessCount = visitStat.SuccessCount
	stat.FailedCount = visitStat.FailedCount
	stat.UnknownCount = visitStat.UnknownCount
	stat.StreamErrorCount = visitStat.StreamErrorCount
	stat.ErrorCodes = errorCodes
	stat.UseTimeP50 = pctStat.UseTimeP50
	stat.UseTimeP95 = pctStat.UseTimeP95
	stat.UseTimeP99 = pctStat.UseTimeP99
	stat.FrtP50 = pctStat.FrtP50
	stat.FrtP95 = pctStat.FrtP95
	stat.FrtP99 = pctStat.FrtP99
	stat.UseTimeHist = histStat.UseTimeHist
	stat.FrtHist = histStat.FrtHist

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

// BillExportQuery identifies one natural-day page inside an immutable bill snapshot.
// ID is the real log primary key, so this is unavailable for display-only IDs.
type BillExportQuery struct {
	Sites     []string
	UserID    int
	TokenID   int
	Group     string
	DayStart  int64
	DayEnd    int64
	CursorAt  int64
	CursorID  int
	BatchSize int
}

func QueryBillExportBatch(ctx context.Context, snapshot *gorm.DB, query BillExportQuery) ([]Log, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, errors.New("账单导出不支持当前日志库")
	}
	if query.DayStart >= query.DayEnd || query.BatchSize <= 0 {
		return nil, errors.New("账单导出查询条件无效")
	}
	// 让时间索引从游标所在秒开始扫描；同一秒内仍用 id 精确翻页。
	startAt := max(query.DayStart, query.CursorAt)
	tx := snapshot.WithContext(ctx).Model(&Log{}).
		Select("id, user_id, created_at, type, username, token_name, model_name, quota, prompt_tokens, completion_tokens, use_time, is_stream, channel_id, token_id, "+logGroupCol+", ip, request_id, other, site, source_id").
		Where("type IN ? AND created_at >= ? AND created_at < ?", []int{LogTypeConsume, LogTypeRefund}, startAt, query.DayEnd).
		Where("created_at > ? OR (created_at = ? AND id > ?)", query.CursorAt, query.CursorAt, query.CursorID)
	if len(query.Sites) != 0 {
		// 仅用于续跑已冻结来源的旧账单。
		tx = tx.Where("source_id = 0 AND site IN ?", query.Sites)
	}
	if query.UserID > 0 {
		tx = tx.Where("user_id = ?", query.UserID)
	}
	if query.TokenID > 0 {
		tx = tx.Where("token_id = ?", query.TokenID)
	}
	if query.Group != "" {
		tx = tx.Where(logGroupCol+" = ?", query.Group)
	}
	var logs []Log
	err := tx.Order("created_at ASC, id ASC").Limit(query.BatchSize).Find(&logs).Error
	return logs, err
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
