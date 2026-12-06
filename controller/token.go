package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type tokenAutoGroupsInput struct {
	Set    bool
	Groups []string
}

func (input *tokenAutoGroupsInput) UnmarshalJSON(data []byte) error {
	input.Set = true
	if strings.TrimSpace(string(data)) == "null" {
		input.Groups = nil
		return nil
	}
	return common.Unmarshal(data, &input.Groups)
}

type tokenRequest struct {
	model.Token
	AutoGroups tokenAutoGroupsInput `json:"auto_groups"`
	// 指针区分“未传”和显式 false：新建时未传即开启，更新时未传则保留原值。
	AllowUserQuotaQuery *bool `json:"allow_user_quota_query"`
	// 未传时保留已有隐私设置，显式 false 才恢复轨迹采集。
	TraceDisabled *bool `json:"trace_disabled"`
	// 同上，指针区分“未传”和显式 0。内嵌 model.Token 上的 DeptId 是值类型，
	// 缺字段会解成 0，直接赋值会把令牌静默踢出部门；显式 0 才是“移出部门”。
	// 由 TestUpdateToken_PreservesDeptWhenFieldOmitted 锁定。
	//
	// 注意：该字段**遮蔽**了内嵌 model.Token.DeptId 的 json tag，解码后内嵌值恒为 0。
	// 读取一律走 tokenOf() / resolveDeptId()，不要直接读 request.Token.DeptId。
	DeptId *int `json:"dept_id"`
}

// tokenOf 取出内嵌 Token 并把被遮蔽的 dept_id 回填，供「创建」语义使用
// （未传 = 不归属任何部门 = 0）。
func (r tokenRequest) tokenOf() model.Token {
	token := r.Token
	if r.DeptId != nil {
		token.DeptId = *r.DeptId
	}
	if r.TraceDisabled != nil {
		token.TraceDisabled = *r.TraceDisabled
	}
	return token
}

// resolveDeptId 供「更新」语义使用：未传 dept_id 则保留 current 的原归属，
// 传了就按传入值（含显式 0 = 移出部门）。
func (r tokenRequest) resolveDeptId(current int) int {
	if r.DeptId != nil {
		return *r.DeptId
	}
	return current
}

type tokenResponse struct {
	*model.Token
	AutoGroups []string `json:"auto_groups"`
}

func maxTokenQuota() int {
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(1_000_000_000).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	if err != nil {
		return common.MaxWalletQuota
	}
	return quota
}

func buildMaskedTokenResponse(token *model.Token) *tokenResponse {
	if token == nil {
		return nil
	}
	maskedToken := *token
	maskedToken.Key = token.GetMaskedKey()
	autoGroups, err := token.GetAutoGroups()
	if err != nil {
		common.SysError(common.LogText("failed to parse auto groups for token %d: %v", token.Id, err))
		autoGroups = nil
	}
	if len(autoGroups) == 0 {
		autoGroups = nil
	}
	return &tokenResponse{Token: &maskedToken, AutoGroups: autoGroups}
}

// 返回 []*tokenResponse（上游）而非 []*model.Token：tokenResponse 额外带
// auto_groups 字段，列表接口少了它前端读不到令牌级自动分组。我方的部门名批量
// 回填保留 —— DeptName 是 model.Token 上的字段，经内嵌指针仍可写。
func buildMaskedTokenResponses(tokens []*model.Token) []*tokenResponse {
	maskedTokens := make([]*tokenResponse, 0, len(tokens))
	// Collect unique dept IDs
	deptIds := make(map[int]bool)
	for _, token := range tokens {
		if token.DeptId > 0 {
			deptIds[token.DeptId] = true
		}
	}
	// Batch load dept names
	deptNames := make(map[int]string)
	for deptId := range deptIds {
		dept, err := model.GetTokenDeptById(deptId)
		if err == nil {
			deptNames[deptId] = dept.Name
		}
	}
	for _, token := range tokens {
		masked := buildMaskedTokenResponse(token)
		if name, ok := deptNames[masked.DeptId]; ok {
			masked.DeptName = name
		}
		maskedTokens = append(maskedTokens, masked)
	}
	return maskedTokens
}

func getTokenRequestUserGroup(c *gin.Context) (string, error) {
	if userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup); userGroup != "" {
		return userGroup, nil
	}
	if userGroup := c.GetString("group"); userGroup != "" {
		return userGroup, nil
	}
	return model.GetUserGroup(c.GetInt("id"), false)
}

func setTokenAutoGroups(c *gin.Context, token *model.Token, groups []string) bool {
	if len(groups) == 0 {
		if err := token.SetAutoGroups(nil); err != nil {
			common.ApiError(c, err)
			return false
		}
		return true
	}

	maxCount := setting.GetMaxTokenAutoGroups()
	if len(groups) > maxCount {
		common.ApiErrorT(c, "A token can select at most {{max}} Auto groups", map[string]any{"max": maxCount})
		return false
	}

	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	seen := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		if _, ok := seen[group]; ok {
			common.ApiErrorT(c, "Auto group {{group}} is duplicated", map[string]any{"group": group})
			return false
		}
		seen[group] = struct{}{}
		if !service.IsUserSelectableGroup(userGroup, group) {
			common.ApiErrorT(c, "Auto group {{group}} is unavailable or unauthorized", map[string]any{"group": group})
			return false
		}
	}

	if err := token.SetAutoGroups(groups); err != nil {
		common.ApiError(c, err)
		return false
	}
	return true
}

func GetAllTokens(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	tokens, err := model.GetAllUserTokens(userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	total, _ := model.CountUserTokens(userId)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponses(tokens))
	common.ApiSuccess(c, pageInfo)
}

func SearchTokens(c *gin.Context) {
	userId := c.GetInt("id")
	keyword := c.Query("keyword")
	token := c.Query("token")

	pageInfo := common.GetPageQuery(c)

	tokens, total, err := model.SearchUserTokens(userId, keyword, token, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponses(tokens))
	common.ApiSuccess(c, pageInfo)
}

func GetToken(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token, err := model.GetTokenByIds(id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildMaskedTokenResponse(token))
}

func GetTokenAutoGroups(c *gin.Context) {
	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"groups":    service.GetUserAutoGroup(userGroup),
		"max_count": setting.GetMaxTokenAutoGroups(),
	})
}

func GetTokenKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token, err := model.GetTokenByIds(id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	params["id"], params["name"] = token.Id, token.Name
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	common.ApiSuccess(c, gin.H{
		"key": token.GetFullKey(),
	})
}

func GetTokenStatus(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	userId := c.GetInt("id")
	token, err := model.GetTokenByIds(tokenId, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	expiredAt := token.ExpiredTime
	if expiredAt == -1 {
		expiredAt = 0
	}
	c.JSON(http.StatusOK, gin.H{
		"object":          "credit_summary",
		"total_granted":   token.RemainQuota,
		"total_used":      0, // not supported currently
		"total_available": token.RemainQuota,
		"expires_at":      expiredAt * 1000,
	})
}

func GetTokenUsage(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "No Authorization header",
		})
		return
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "Invalid Bearer token",
		})
		return
	}
	tokenKey := parts[1]

	token, err := model.GetTokenByKey(strings.TrimPrefix(tokenKey, "sk-"), false)
	if err != nil {
		common.SysError(common.LogText("failed to get token by key: %s", err.Error()))
		common.ApiErrorI18n(c, i18n.MsgTokenGetInfoFailed)
		return
	}

	expiredAt := token.ExpiredTime
	if expiredAt == -1 {
		expiredAt = 0
	}

	data := gin.H{
		"object":               "token_usage",
		"name":                 token.Name,
		"total_granted":        token.RemainQuota + token.UsedQuota,
		"total_used":           token.UsedQuota,
		"total_available":      token.RemainQuota,
		"unlimited_quota":      token.UnlimitedQuota,
		"model_limits":         token.GetModelLimitsMap(),
		"model_limits_enabled": token.ModelLimitsEnabled,
		"expires_at":           expiredAt,
	}
	// 用户额度只在令牌允许时返回；IP 白名单已由 TokenAuthReadOnly 检查。
	if token.AllowUserQuotaQuery {
		userQuota, err := model.GetUserQuota(token.UserId, false)
		var userUsedQuota int
		if err == nil {
			userUsedQuota, err = model.GetUserUsedQuota(token.UserId)
		}
		if err != nil {
			common.SysError(common.LogText("failed to get user quota: %s", err.Error()))
			common.ApiErrorI18n(c, i18n.MsgTokenGetInfoFailed)
			return
		}
		data["user_quota"] = gin.H{
			"total_available": userQuota,
			"total_used":      userUsedQuota,
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    true,
		"message": "ok",
		"data":    data,
	})
}

func AddToken(c *gin.Context) {
	request := tokenRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// tokenOf 回填被 request.DeptId 遮蔽的 dept_id；创建语义下未传即 0。
	token := request.tokenOf()
	if len(token.Name) > 50 {
		common.ApiErrorT(c, "Token name is too long")
		return
	}
	params := tokenAuditParams(c)
	params["name"] = token.Name
	// 非无限额度时，检查额度值是否超出有效范围
	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorT(c, "Quota value cannot be negative")
			return
		}
		maxQuotaValue := maxTokenQuota()
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorT(c, "Quota value exceeds valid range, maximum is {{max}}", map[string]any{"max": logger.FormatQuota(maxQuotaValue)})
			return
		}
	}
	// 部门额度校验：令牌额度不能超过部门额度上限
	if token.DeptId > 0 && !token.UnlimitedQuota && token.RemainQuota > 0 {
		if err := validateTokenQuotaAgainstDept(c, token.DeptId, 0, token.RemainQuota); err != nil {
			return
		}
	}
	// 检查用户令牌数量是否已达上限
	maxTokens := operation_setting.GetMaxUserTokens()
	count, err := model.CountUserTokens(c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if int(count) >= maxTokens {
		common.ApiErrorT(c, "Maximum number of tokens reached ({{max}})", map[string]any{"max": maxTokens})
		return
	}
	if token.Group == "auto" {
		if !setTokenAutoGroups(c, &token, request.AutoGroups.Groups) {
			return
		}
	} else {
		token.CrossGroupRetry = false
		_ = token.SetAutoGroups(nil)
	}
	key, err := common.GenerateKey()
	if err != nil {
		common.ApiErrorT(c, "Failed to generate token")
		common.SysLog(common.LogText("failed to generate token key: %s", err.Error()))
		return
	}
	if !applyAdminTokenPolicy(c, &token) {
		return
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	userTag, _ := model.GetUserTag(c.GetInt("id"))
	if bad, ok := validateTokenGroups(token.GetGroupsList(), userGroup, userTag); !ok {
		common.ApiError(c, fmt.Errorf("无权将令牌分配到分组 %s", bad))
		return
	}
	cleanToken := model.Token{
		UserId:              c.GetInt("id"),
		Name:                token.Name,
		Key:                 key,
		CreatedTime:         common.GetTimestamp(),
		AccessedTime:        common.GetTimestamp(),
		ExpiredTime:         token.ExpiredTime,
		RemainQuota:         token.RemainQuota,
		UnlimitedQuota:      token.UnlimitedQuota,
		ModelLimitsEnabled:  token.ModelLimitsEnabled,
		ModelLimits:         token.ModelLimits,
		AllowIps:            token.AllowIps,
		Group:               token.Group,
		CrossGroupRetry:     token.CrossGroupRetry,
		DeptId:              token.DeptId,
		Remark:              token.Remark,
		TraceDisabled:       token.TraceDisabled,
		RPMLimit:            token.RPMLimit,
		ChannelRouteEnabled: token.ChannelRouteEnabled,
		ChannelRouteId:      token.ChannelRouteId,
		Groups:              token.Groups,
		SmartRouteEnabled:   token.SmartRouteEnabled,
		// 上游新增：令牌级 auto 分组快照，由上面的 setTokenAutoGroups 写入 token。
		// 不带进 cleanToken 的话这份选择不会落库。
		AutoGroups: token.AutoGroups,
	}
	cleanToken.NormalizeGroups()
	cleanToken.AllowUserQuotaQuery = request.AllowUserQuotaQuery == nil || *request.AllowUserQuotaQuery
	err = cleanToken.Insert()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["id"] = cleanToken.Id
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

func DeleteToken(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	token, err := model.GetTokenByIds(id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	params["id"], params["name"] = token.Id, token.Name
	err = token.Delete()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

func UpdateToken(c *gin.Context) {
	userId := c.GetInt("id")
	statusOnly := c.Query("status_only")
	request := tokenRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token := request.Token
	params := tokenAuditParams(c)
	if token.Id > 0 {
		params["id"] = token.Id
	}
	if len(token.Name) > 50 {
		common.ApiErrorT(c, "Token name is too long")
		return
	}
	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorT(c, "Quota value cannot be negative")
			return
		}
		maxQuotaValue := maxTokenQuota()
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorT(c, "Quota value exceeds valid range, maximum is {{max}}", map[string]any{"max": logger.FormatQuota(maxQuotaValue)})
			return
		}
	}
	cleanToken, err := model.GetTokenByIds(token.Id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["name"] = cleanToken.Name
	previous := *cleanToken
	if token.Status == common.TokenStatusEnabled {
		if cleanToken.Status == common.TokenStatusExpired && cleanToken.ExpiredTime <= common.GetTimestamp() && cleanToken.ExpiredTime != -1 {
			common.ApiErrorT(c, "Token has expired and cannot be enabled. Please modify the expiration time or set it to never expire")
			return
		}
		if cleanToken.Status == common.TokenStatusExhausted && cleanToken.RemainQuota <= 0 && !cleanToken.UnlimitedQuota {
			common.ApiErrorT(c, "Token quota is exhausted and cannot be enabled. Please modify the remaining quota or set it to unlimited")
			return
		}
	}
	if statusOnly != "" {
		cleanToken.Status = token.Status
	} else {
		if !applyAdminTokenPolicy(c, &token) {
			return
		}
		// 未带 dept_id 时保留原归属；带了就按传入值（显式 0 = 移出部门）。
		deptId := request.resolveDeptId(cleanToken.DeptId)
		// 部门额度校验
		if deptId > 0 && !token.UnlimitedQuota && token.RemainQuota > 0 {
			if err := validateTokenQuotaAgainstDept(c, deptId, cleanToken.Id, token.RemainQuota); err != nil {
				return
			}
		}
		// If you add more fields, please also update token.Update()
		var userGroup string
		userGroup = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		userTag, _ := model.GetUserTag(c.GetInt("id"))
		if bad, ok := validateTokenGroups(token.GetGroupsList(), userGroup, userTag); !ok {
			common.ApiError(c, fmt.Errorf("无权将令牌分配到分组 %s", bad))
			return
		}
		cleanToken.Name = token.Name
		cleanToken.ExpiredTime = token.ExpiredTime
		// 刻意不接受请求体里的 remain_quota，理由同 UpdateTokenAdmin：
		// 余额改动一律走 AdjustTokenQuota，避免表单旧快照覆盖并发扣费。
		cleanToken.UnlimitedQuota = token.UnlimitedQuota
		cleanToken.ModelLimitsEnabled = token.ModelLimitsEnabled
		cleanToken.ModelLimits = token.ModelLimits
		cleanToken.AllowIps = token.AllowIps
		if request.AllowUserQuotaQuery != nil {
			cleanToken.AllowUserQuotaQuery = *request.AllowUserQuotaQuery
		}
		cleanToken.Group = token.Group
		cleanToken.CrossGroupRetry = token.CrossGroupRetry
		cleanToken.Groups = token.Groups
		cleanToken.DeptId = deptId
		cleanToken.Remark = token.Remark
		cleanToken.RPMLimit = token.RPMLimit
		cleanToken.ChannelRouteEnabled = token.ChannelRouteEnabled
		cleanToken.ChannelRouteId = token.ChannelRouteId
		cleanToken.SmartRouteEnabled = token.SmartRouteEnabled
		if request.TraceDisabled != nil {
			cleanToken.TraceDisabled = *request.TraceDisabled
		}
		cleanToken.NormalizeGroups()
		// 上游：非 auto 分组时清掉 auto 快照与跨组重试；auto 且本次请求显式带了
		// auto_groups 才重设（AutoGroups.Set 区分「未传」与「传空数组」）。
		// 注意这段要放在 CrossGroupRetry 赋值之后，否则非 auto 的清零会被覆盖。
		if token.Group != "auto" {
			cleanToken.CrossGroupRetry = false
			_ = cleanToken.SetAutoGroups(nil)
		} else if request.AutoGroups.Set {
			if !setTokenAutoGroups(c, cleanToken, request.AutoGroups.Groups) {
				return
			}
		}
	}
	err = cleanToken.Update()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["name"] = cleanToken.Name
	if statusOnly != "" {
		params["from"], params["to"] = previous.Status, cleanToken.Status
	} else {
		changedFields := []string{}
		for _, field := range []struct {
			name    string
			changed bool
		}{
			{"name", previous.Name != cleanToken.Name},
			{"expired_time", previous.ExpiredTime != cleanToken.ExpiredTime},
			{"remain_quota", previous.RemainQuota != cleanToken.RemainQuota},
			{"unlimited_quota", previous.UnlimitedQuota != cleanToken.UnlimitedQuota},
			{"model_limits_enabled", previous.ModelLimitsEnabled != cleanToken.ModelLimitsEnabled},
			{"model_limits", previous.ModelLimits != cleanToken.ModelLimits},
			{"allow_ips", (previous.AllowIps == nil) != (cleanToken.AllowIps == nil) ||
				(previous.AllowIps != nil && cleanToken.AllowIps != nil && *previous.AllowIps != *cleanToken.AllowIps)},
			{"allow_user_quota_query", previous.AllowUserQuotaQuery != cleanToken.AllowUserQuotaQuery},
			{"trace_disabled", previous.TraceDisabled != cleanToken.TraceDisabled},
			{"group", previous.Group != cleanToken.Group},
			{"cross_group_retry", previous.CrossGroupRetry != cleanToken.CrossGroupRetry},
			{"auto_groups", previous.AutoGroups != cleanToken.AutoGroups},
		} {
			if field.changed {
				changedFields = append(changedFields, field.name)
			}
		}
		params["changed_fields"] = changedFields
	}
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildMaskedTokenResponse(cleanToken),
	})
}

type TokenBatch struct {
	Ids []int `json:"ids"`
}

// validateTokenGroups 校验令牌可用分组是否都在用户可用分组内。
// 返回首个越权分组名与是否全部合法；空分组恒合法。
func validateTokenGroups(groups []string, userGroup string, userTag string) (string, bool) {
	if len(groups) == 0 {
		return "", true
	}
	usable := service.GetUserUsableGroups(userGroup, userTag)
	for _, g := range groups {
		if g == "" {
			continue
		}
		if _, ok := usable[g]; !ok {
			return g, false
		}
	}
	return "", true
}

// validateTokenQuotaAgainstDept 校验令牌额度是否超过部门额度上限。
// excludeTokenId > 0 时排除该令牌自身（用于更新场景）。
// 校验失败时直接写 response 并返回 error。
func validateTokenQuotaAgainstDept(c *gin.Context, deptId int, excludeTokenId int, tokenQuota int) error {
	dept, err := model.GetTokenDeptById(deptId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return err
	}
	if dept.QuotaLimit <= 0 {
		return nil // 无限额度，不校验
	}
	// 单令牌额度不能超过部门上限
	if tokenQuota > dept.QuotaLimit {
		common.ApiErrorI18n(c, i18n.MsgTokenQuotaExceedDeptLimit, map[string]any{
			"DeptLimit": logger.FormatQuota(dept.QuotaLimit),
		})
		return fmt.Errorf("token quota exceeds dept limit")
	}
	// 部门下所有令牌额度总和不能超过部门上限
	allocated, err := model.GetTokensRemainQuotaSumByDeptId(deptId, excludeTokenId)
	if err != nil {
		common.ApiError(c, err)
		return err
	}
	if allocated+tokenQuota > dept.QuotaLimit {
		common.ApiErrorI18n(c, i18n.MsgTokenSumExceedDeptLimit, map[string]any{
			"DeptLimit": logger.FormatQuota(dept.QuotaLimit),
			"Allocated": logger.FormatQuota(allocated),
		})
		return fmt.Errorf("token sum exceeds dept limit")
	}
	return nil
}

func DeleteTokenBatch(c *gin.Context) {
	tokenBatch := TokenBatch{}
	if err := c.ShouldBindJSON(&tokenBatch); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	params := tokenBatchAuditParams(c, tokenBatch.Ids)
	if len(tokenBatch.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userId := c.GetInt("id")
	count, err := model.BatchDeleteTokens(tokenBatch.Ids, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["count"] = count
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
}

func GetTokenKeysBatch(c *gin.Context) {
	tokenBatch := TokenBatch{}
	if err := c.ShouldBindJSON(&tokenBatch); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	params := tokenBatchAuditParams(c, tokenBatch.Ids)
	if len(tokenBatch.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if len(tokenBatch.Ids) > 100 {
		common.ApiErrorT(c, "Too many items in batch request, maximum is {{max}}", map[string]any{"max": 100})
		return
	}
	userId := c.GetInt("id")
	tokens, err := model.GetTokenKeysByIds(tokenBatch.Ids, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	keysMap := make(map[int]string)
	returnedIDs := make([]int, 0, len(tokens))
	for _, t := range tokens {
		keysMap[t.Id] = t.GetFullKey()
		returnedIDs = append(returnedIDs, t.Id)
	}
	params["count"] = len(tokens)
	params["returned_ids"] = returnedIDs
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	common.ApiSuccess(c, gin.H{"keys": keysMap})
}

// applyAdminTokenPolicy 处理管理员级令牌策略字段（RPMLimit / ChannelRouteEnabled / ChannelRouteId）。
// 非管理员请求会静默清零这些字段；任何角色都会执行字段间一致性校验。
// 校验失败时已写 response，调用方应直接 return。
func applyAdminTokenPolicy(c *gin.Context, token *model.Token) bool {
	if c.GetInt("role") < common.RoleAdminUser {
		token.RPMLimit = 0
		token.ChannelRouteEnabled = false
		token.ChannelRouteId = 0
	}
	if token.RPMLimit < 0 {
		token.RPMLimit = 0
	}
	if token.ChannelRouteEnabled && token.ChannelRouteId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenChannelRouteIdRequired)
		return false
	}
	return true
}

// buildMaskedTokenResponsesForAdmin 管理员视图：复用 buildMaskedTokenResponses + 批量填充 username
func buildMaskedTokenResponsesForAdmin(tokens []*model.Token) []*tokenResponse {
	if len(tokens) == 0 {
		return []*tokenResponse{}
	}

	// 复用现有逻辑：填充 dept_name + 掩码 key
	maskedTokens := buildMaskedTokenResponses(tokens)

	// 收集 userId 去重
	userIdMap := make(map[int]bool)
	for _, token := range maskedTokens {
		if token.UserId > 0 {
			userIdMap[token.UserId] = true
		}
	}

	userIds := make([]int, 0, len(userIdMap))
	for id := range userIdMap {
		userIds = append(userIds, id)
	}

	// 批量查 username（避免 N+1）
	idToName, err := model.GetUsernamesByIds(userIds)
	if err != nil {
		common.SysLog("failed to get usernames: " + err.Error())
		idToName = make(map[int]string)
	}

	// 填充 username
	for _, token := range maskedTokens {
		if name, ok := idToName[token.UserId]; ok {
			token.Username = name
		}
	}

	return maskedTokens
}

// requireAdmin 显式校验管理员角色（路由层 AdminAuth 已校验，此处双重确认）
func requireAdmin(c *gin.Context) bool {
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorI18n(c, i18n.MsgUnauthorized)
		return false
	}
	return true
}

// GetAllTokensAdmin 管理员查询所有用户的令牌列表（分页）
func GetAllTokensAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	pageInfo := common.GetPageQuery(c)
	tokens, err := model.GetAllTokensForAdmin(pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	total, _ := model.CountAllTokens()
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponsesForAdmin(tokens))
	common.ApiSuccess(c, pageInfo)
}

// SearchAllTokensAdmin 管理员多维搜索所有用户令牌
func SearchAllTokensAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	keyword := c.Query("keyword")
	tokenQ := c.Query("token")
	username := c.Query("username")
	group := c.Query("group")

	var status *int
	if statusStr := c.Query("status"); statusStr != "" {
		if s, err := strconv.Atoi(statusStr); err == nil {
			status = &s
		}
	}

	pageInfo := common.GetPageQuery(c)

	params := model.AdminTokenSearchParams{
		Keyword:  keyword,
		Token:    tokenQ,
		Username: username,
		Status:   status,
		Group:    group,
	}

	tokens, total, err := model.SearchAllTokensForAdmin(params, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponsesForAdmin(tokens))
	common.ApiSuccess(c, pageInfo)
}

// UpdateTokenAdmin 管理员跨用户更新令牌（不校验 userId 匹配）
func UpdateTokenAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	statusOnly := c.Query("status_only")
	// 绑到 tokenRequest 而非裸 model.Token：需要 DeptId 指针区分“未传”和显式 0，
	// 否则不带 dept_id 的管理员编辑会把令牌静默踢出部门（同 UpdateToken）。
	request := tokenRequest{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	token := request.Token

	if len(token.Name) > 50 {
		common.ApiErrorI18n(c, i18n.MsgTokenNameTooLong)
		return
	}

	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorI18n(c, i18n.MsgTokenQuotaNegative)
			return
		}
		maxQuotaValue := int((1000000000 * common.QuotaPerUnit))
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorI18n(c, i18n.MsgTokenQuotaExceedMax, map[string]any{"Max": maxQuotaValue})
			return
		}
	}

	// 跨用户读取（不带 userId 约束）
	cleanToken, err := model.GetTokenById(token.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if token.Status == common.TokenStatusEnabled {
		if cleanToken.Status == common.TokenStatusExpired && cleanToken.ExpiredTime <= common.GetTimestamp() && cleanToken.ExpiredTime != -1 {
			common.ApiErrorI18n(c, i18n.MsgTokenExpiredCannotEnable)
			return
		}
		if cleanToken.Status == common.TokenStatusExhausted && cleanToken.RemainQuota <= 0 && !cleanToken.UnlimitedQuota {
			common.ApiErrorI18n(c, i18n.MsgTokenExhaustedCannotEable)
			return
		}
	}

	if statusOnly != "" {
		cleanToken.Status = token.Status
	} else {
		// 管理员策略字段（管理员调用必通过）
		if !applyAdminTokenPolicy(c, &token) {
			return
		}
		// 未带 dept_id 时保留原归属；带了就按传入值（显式 0 = 移出部门）。
		deptId := request.resolveDeptId(cleanToken.DeptId)
		// 部门额度校验
		if deptId > 0 && !token.UnlimitedQuota && token.RemainQuota > 0 {
			if err := validateTokenQuotaAgainstDept(c, deptId, cleanToken.Id, token.RemainQuota); err != nil {
				return
			}
		}
		userGroup, _ := model.GetUserGroup(cleanToken.UserId, false)
		userTag, _ := model.GetUserTag(cleanToken.UserId)
		if bad, ok := validateTokenGroups(token.GetGroupsList(), userGroup, userTag); !ok {
			common.ApiError(c, fmt.Errorf("无权将令牌分配到分组 %s", bad))
			return
		}
		cleanToken.Name = token.Name
		cleanToken.ExpiredTime = token.ExpiredTime
		// 刻意不接受请求体里的 remain_quota：余额改动一律走 AdjustTokenQuota
		// （POST /api/token/all/:id/quota），以免表单旧快照覆盖并发扣费。
		cleanToken.UnlimitedQuota = token.UnlimitedQuota
		cleanToken.ModelLimitsEnabled = token.ModelLimitsEnabled
		cleanToken.ModelLimits = token.ModelLimits
		cleanToken.AllowIps = token.AllowIps
		cleanToken.Group = token.Group
		cleanToken.CrossGroupRetry = token.CrossGroupRetry
		cleanToken.Groups = token.Groups
		cleanToken.DeptId = deptId
		cleanToken.Remark = token.Remark
		cleanToken.RPMLimit = token.RPMLimit
		cleanToken.ChannelRouteEnabled = token.ChannelRouteEnabled
		cleanToken.ChannelRouteId = token.ChannelRouteId
		cleanToken.SmartRouteEnabled = token.SmartRouteEnabled
		if request.TraceDisabled != nil {
			cleanToken.TraceDisabled = *request.TraceDisabled
		}
		cleanToken.NormalizeGroups()
	}

	if err := cleanToken.Update(); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildMaskedTokenResponse(cleanToken),
	})
}

// AdjustTokenQuotaRequest 是令牌余额调整的请求体。
// Mode 取 add / subtract，Value 始终为正数（方向由 Mode 决定），避免
// 「负数 + subtract」这类双重否定在前后端之间产生歧义。
type AdjustTokenQuotaRequest struct {
	Mode   string `json:"mode"`
	Value  int    `json:"value"`
	Remark string `json:"remark"`
}

// parseTokenQuotaAdjustDelta 解析并校验调整请求，返回带符号的增量。
// 请求体用「正数 value + mode 方向」而非带符号数值，故方向在此转成符号。
// 校验失败时已向客户端写入响应，调用方直接返回即可。
func parseTokenQuotaAdjustDelta(c *gin.Context) (delta int, req AdjustTokenQuotaRequest, ok bool) {
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return 0, req, false
	}
	if req.Value <= 0 {
		common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
		return 0, req, false
	}
	switch req.Mode {
	case "add":
		return req.Value, req, true
	case "subtract":
		return -req.Value, req, true
	default:
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return 0, req, false
	}
}

// applyTokenQuotaAdjust 执行一次余额调整：上限校验 → 原子增量 → 审计 → 响应。
// 管理员与用户两条路径的差别仅在于「如何取到 token」（是否限定 user_id），
// 取到之后的调整语义完全相同，故收敛到这里，避免两份实现各自漂移。
func applyTokenQuotaAdjust(c *gin.Context, token *model.Token, delta int, req AdjustTokenQuotaRequest) {
	if token.UnlimitedQuota {
		common.ApiError(c, fmt.Errorf("该令牌为无限额度，调整余额无意义"))
		return
	}

	if delta > 0 {
		maxQuotaValue := int((1000000000 * common.QuotaPerUnit))
		if token.RemainQuota+delta > maxQuotaValue {
			common.ApiErrorI18n(c, i18n.MsgTokenQuotaExceedMax, map[string]any{"Max": maxQuotaValue})
			return
		}
		// 部门额度校验与编辑路径同源：调整后的目标余额同样受部门上限约束，
		// 否则这个新接口会成为绕过部门限额的后门。
		if token.DeptId > 0 {
			if err := validateTokenQuotaAgainstDept(c, token.DeptId, token.Id, token.RemainQuota+delta); err != nil {
				return
			}
		}
	}

	result, err := model.AdjustTokenQuota(token.Id, token.Key, delta)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	action := "token.quota_add"
	if delta < 0 {
		action = "token.quota_subtract"
	}
	// 用 FormatQuota 而非 LogQuota：后者会附加「额度」后缀，拼进句子会得到
	// 「增加额度 ＄100.000000 额度」这样的重复表述。
	params := map[string]interface{}{
		"id":    token.Id,
		"name":  token.Name,
		"quota": logger.FormatQuota(req.Value),
		"from":  logger.FormatQuota(result.Before),
		"to":    logger.FormatQuota(result.After),
	}
	if req.Remark != "" {
		params["remark"] = req.Remark
	}
	// 日志一律归属令牌所有者，便于在该用户的使用日志里看到余额变动。
	// 操作者是否为管理员决定走哪个审计入口：管理员代操作要留下 admin_info
	// （谁动了别人的额度），用户调自己的令牌没有「管理员操作者」，写 admin_info
	// 会凭空造出一个管理员身份。
	if c.GetInt("id") == token.UserId {
		recordUserSecurityAudit(c, token.UserId, action, params)
	} else {
		recordManageAuditFor(c, token.UserId, action, params)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"remain_quota": result.After,
			"before":       result.Before,
			"delta":        result.Delta,
		},
	})
}

// AdjustTokenQuotaAdmin 管理员调整任意用户的令牌余额（原子增量 + 审计）。
//
// 独立于 UpdateTokenAdmin 存在的原因：编辑接口是「整个表单整值覆盖」语义，
// 而余额是并发热字段，表单里的值是页面加载时的旧快照。管理员填写期间若发生
// 扣费，覆盖写会把这笔扣费抹掉（少扣费）。这里只接受增量，由数据库在行锁内
// 完成 remain_quota = remain_quota + delta，与并发扣费天然不冲突。
func AdjustTokenQuotaAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	delta, req, ok := parseTokenQuotaAdjustDelta(c)
	if !ok {
		return
	}

	// 跨用户读取（不带 userId 约束）
	token, err := model.GetTokenById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	applyTokenQuotaAdjust(c, token, delta, req)
}

// AdjustTokenQuotaSelf 用户调整自己令牌的余额。
//
// 放开给普通用户的依据：令牌额度不是钱，而是用户给自己设的消费上限。真正的
// 门槛是账户额度（users.quota），每次消费都查，用户改不了；令牌额度与它是两个
// 独立计数器（见 service.PostConsumeQuota，一次消费各扣一笔，无划转关系）。
// 用户建令牌时本就能任意填写额度、甚至直接勾「无限额度」取消闸门，故编辑时
// 不让调只是不一致，没有安全收益。
//
// 归属校验走 GetTokenByIds 强制带 user_id 条件，越权改他人令牌会查不到记录。
func AdjustTokenQuotaSelf(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	delta, req, ok := parseTokenQuotaAdjustDelta(c)
	if !ok {
		return
	}

	token, err := model.GetTokenByIds(id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	applyTokenQuotaAdjust(c, token, delta, req)
}

// DeleteTokenAdmin 管理员跨用户删除令牌
func DeleteTokenAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := model.DeleteTokenByIdForAdmin(id); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

// recordAdminTokenKeyAccess 记录管理员跨用户读取令牌明文密钥的审计日志。
// Reason: 管理员可在"所有令牌"页查看任意用户的明文密钥，属于敏感操作；
// 日志归属为令牌持有人，使其在自己的日志页可见，便于安全审计与追责。
func recordAdminTokenKeyAccess(c *gin.Context, action string, ownerId int, tokenId int, tokenName string) {
	adminId := c.GetInt("id")
	if ownerId == adminId {
		return // 自己访问自己的令牌不记录，避免噪音
	}
	adminName := c.GetString("username")
	// 上游把 adminInfo 从裸 map 换成了结构化的 *AuditAdminInfo + *AuditOperation：
	// 管理员身份进 AdminInfo，被操作对象进 Op.Params，并传入 gin.Context 以便
	// 记录 actor role / request id。原先放在 map 里的 admin_id / admin_name 由
	// AdminInfo 承载，不再手工拼 key。
	model.RecordLogWithAdminInfo(ownerId, model.LogTypeManage,
		fmt.Sprintf("管理员 %s(ID:%d) 查看了令牌 %s(ID:%d) 的明文密钥",
			adminName, adminId, tokenName, tokenId),
		&model.AuditAdminInfo{
			AdminID:       adminId,
			AdminUsername: adminName,
			AdminRole:     c.GetInt("role"),
		},
		&model.AuditOperation{
			Action: action,
			Params: model.AuditFields{
				"token_id":   tokenId,
				"token_name": tokenName,
				"ip":         c.ClientIP(),
			},
		},
		c)
}

// GetTokenKeyAdmin 管理员跨用户获取单个令牌的明文密钥
func GetTokenKeyAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token, err := model.GetTokenById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordAdminTokenKeyAccess(c, "view_token_key", token.UserId, token.Id, token.Name)
	common.ApiSuccess(c, gin.H{
		"key": token.GetFullKey(),
	})
}

// GetTokenKeysBatchAdmin 管理员跨用户批量获取令牌的明文密钥
func GetTokenKeysBatchAdmin(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	tokenBatch := TokenBatch{}
	if err := c.ShouldBindJSON(&tokenBatch); err != nil || len(tokenBatch.Ids) == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if len(tokenBatch.Ids) > 100 {
		common.ApiErrorI18n(c, i18n.MsgBatchTooMany, map[string]any{"Max": 100})
		return
	}
	tokens, err := model.GetTokenKeysByIdsForAdmin(tokenBatch.Ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	keysMap := make(map[int]string, len(tokens))
	for _, t := range tokens {
		keysMap[t.Id] = t.GetFullKey()
		recordAdminTokenKeyAccess(c, "view_token_key_batch", t.UserId, t.Id, t.Name)
	}
	common.ApiSuccess(c, gin.H{"keys": keysMap})
}
