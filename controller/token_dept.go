package controller

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// tokenDeptWithCount wraps TokenDept with an extra token_count field for list responses.
type tokenDeptWithCount struct {
	model.TokenDept
	TokenCount int64 `json:"token_count"`
}

// GetTokenDepts returns the current user's token depts (paginated), each with token_count.
func GetTokenDepts(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)

	depts, total, err := model.GetAllTokenDeptsByUserId(userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	items := make([]tokenDeptWithCount, 0, len(depts))
	for _, d := range depts {
		cnt, _ := model.CountTokensByDeptId(d.Id)
		items = append(items, tokenDeptWithCount{TokenDept: *d, TokenCount: cnt})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

// CreateTokenDept creates a new token dept for the current user.
func CreateTokenDept(c *gin.Context) {
	userId := c.GetInt("id")
	var dept model.TokenDept
	if err := c.ShouldBindJSON(&dept); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if dept.Name == "" {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNameEmpty)
		return
	}
	if len(dept.Name) > 100 {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNameTooLong)
		return
	}
	if dept.QuotaLimit < 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaNegative)
		return
	}

	if dup, err := isTokenDeptNameDuplicated(userId, 0, dept.Name); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	} else if dup {
		common.ApiErrorI18n(c, i18n.MsgAlreadyExists)
		return
	}

	dept.UserId = userId
	if err := dept.Insert(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgCreateFailed)
		return
	}
	common.ApiSuccess(c, dept)
}

// UpdateTokenDept updates an existing token dept.
func UpdateTokenDept(c *gin.Context) {
	userId := c.GetInt("id")
	var dept model.TokenDept
	if err := c.ShouldBindJSON(&dept); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if dept.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	if dept.Name == "" {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNameEmpty)
		return
	}
	if len(dept.Name) > 100 {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNameTooLong)
		return
	}
	if dept.QuotaLimit < 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaNegative)
		return
	}

	existing, err := model.GetTokenDeptByIds(dept.Id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return
	}

	if dup, err := isTokenDeptNameDuplicated(userId, dept.Id, dept.Name); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	} else if dup {
		common.ApiErrorI18n(c, i18n.MsgAlreadyExists)
		return
	}

	// 缩减额度时校验：新上限不能低于已分配的令牌额度总和
	if dept.QuotaLimit > 0 && dept.QuotaLimit < existing.QuotaLimit {
		allocated, err := model.GetTokensRemainQuotaSumByDeptId(dept.Id, 0)
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
			return
		}
		if dept.QuotaLimit < allocated {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptLimitBelowAllocated, map[string]any{
				"Allocated": logger.FormatQuota(allocated),
			})
			return
		}
	}

	existing.Name = dept.Name
	existing.QuotaLimit = dept.QuotaLimit
	existing.ModelLimitsEnabled = dept.ModelLimitsEnabled
	existing.ModelLimits = dept.ModelLimits
	existing.Status = dept.Status
	if err := existing.Update(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}
	// 清除 Redis 缓存
	if common.RedisEnabled {
		_ = model.CacheDeleteTokenDept(existing.Id)
	}
	common.ApiSuccess(c, existing)
}

// DeleteTokenDept deletes a token dept.
func DeleteTokenDept(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	dept, err := model.GetTokenDeptByIds(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return
	}
	if err := dept.Delete(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgDeleteFailed)
		return
	}
	// 清除 Redis 缓存
	if common.RedisEnabled {
		_ = model.CacheDeleteTokenDept(id)
	}
	common.ApiSuccess(c, nil)
}

// GetTokenDeptTokens returns the tokens belonging to a specific dept.
func GetTokenDeptTokens(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	if _, err := model.GetTokenDeptByIds(id, userId); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return
	}
	tokens, err := model.GetTokensByDeptId(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}
	common.ApiSuccess(c, buildMaskedTokenResponses(tokens))
}

// updateTokenDeptTokensReq is the request body for UpdateTokenDeptTokens.
type updateTokenDeptTokensReq struct {
	TokenIds []int `json:"token_ids"`
}

// UpdateTokenDeptTokens batch-sets which tokens belong to a dept.
func UpdateTokenDeptTokens(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	if _, err := model.GetTokenDeptByIds(id, userId); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return
	}
	var req updateTokenDeptTokensReq
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// Capture the source depts BEFORE reassigning: a token pulled in from another
	// dept would otherwise leave that dept's used_quota still counting its usage,
	// permanently over-reserving the source dept's budget. Startup's
	// RecalcAllTokenDeptUsedQuotas masked this (a restart self-heals), but the
	// drift persists for the whole uptime.
	affectedDeptIds, err := model.GetDeptIdsOfTokens(req.TokenIds, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	if err := model.UnlinkTokensFromDept(id); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	if len(req.TokenIds) > 0 {
		if err := model.AssignTokensToDept(req.TokenIds, userId, id); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
			return
		}
	}

	// Always recalc the target dept, plus every source dept we took tokens from.
	recalcIds := append([]int{id}, affectedDeptIds...)
	seen := make(map[int]bool, len(recalcIds))
	for _, deptId := range recalcIds {
		if deptId <= 0 || seen[deptId] {
			continue
		}
		seen[deptId] = true
		if err := model.RecalcTokenDeptUsedQuota(deptId); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
			return
		}
		if common.RedisEnabled {
			_ = model.CacheDeleteTokenDept(deptId)
		}
	}
	common.ApiSuccess(c, nil)
}

// GetAllTokenDeptsAdmin returns all token depts (admin).
func GetAllTokenDeptsAdmin(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userIdStr := c.Query("user_id")
	userId := 0
	if userIdStr != "" {
		userId, _ = strconv.Atoi(userIdStr)
	}
	depts, total, err := model.GetAllTokenDepts(userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	items := make([]tokenDeptWithCount, 0, len(depts))
	for _, d := range depts {
		cnt, _ := model.CountTokensByDeptId(d.Id)
		items = append(items, tokenDeptWithCount{TokenDept: *d, TokenCount: cnt})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

func isTokenDeptNameDuplicated(userId int, excludeId int, name string) (bool, error) {
	return model.IsTokenDeptNameDuplicated(userId, excludeId, name)
}

// --- Token Dept Diagnose ---

type diagnoseWarning struct {
	Type   string   `json:"type"`
	Models []string `json:"models,omitempty"`
}

type diagnoseTokenResult struct {
	TokenId             int               `json:"token_id"`
	TokenName           string            `json:"token_name"`
	TokenGroup          string            `json:"token_group"`
	TokenModelLimits    []string          `json:"token_model_limits,omitempty"`
	GroupAvailModels    []string          `json:"group_available_models"`
	EffectiveModels     []string          `json:"effective_models"`
	Warnings            []diagnoseWarning `json:"warnings"`
}

type diagnoseResponse struct {
	DeptName              string                `json:"dept_name"`
	DeptModels            []string              `json:"dept_models"`
	DeptModelLimitEnabled bool                  `json:"dept_model_limit_enabled"`
	DeptWarnings          []diagnoseWarning     `json:"dept_warnings"`
	TokenResults          []diagnoseTokenResult `json:"token_results"`
	HasIssues             bool                  `json:"has_issues"`
}

// DiagnoseTokenDept checks model permission consistency for all tokens in a dept.
func DiagnoseTokenDept(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	dept, err := model.GetTokenDeptByIds(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptNotFound)
		return
	}

	tokens, err := model.GetTokensByDeptId(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	deptModels := dept.GetModelLimits()
	deptModelsMap := dept.GetModelLimitsMap()

	// --- Quota diagnostics ---
	var deptWarnings []diagnoseWarning

	// Check 1: dept quota exceeds user quota
	if dept.QuotaLimit > 0 {
		allDeptsQuotaSum, err := model.GetUserTokenDeptsQuotaSum(userId, 0)
		if err == nil {
			userQuota, err2 := model.GetUserQuota(userId, false)
			if err2 == nil && allDeptsQuotaSum > userQuota {
				deptWarnings = append(deptWarnings, diagnoseWarning{
					Type: "dept_quota_exceeds_user",
				})
			}
		}
	}

	// Check 2: token quota sum exceeds dept limit
	if dept.QuotaLimit > 0 {
		tokenQuotaSum, err := model.GetTokensRemainQuotaSumByDeptId(id, 0)
		if err == nil && tokenQuotaSum > dept.QuotaLimit {
			deptWarnings = append(deptWarnings, diagnoseWarning{
				Type: "token_quota_sum_exceeds_dept",
			})
		}
	}

	resp := diagnoseResponse{
		DeptName:              dept.Name,
		DeptModels:            deptModels,
		DeptModelLimitEnabled: dept.ModelLimitsEnabled,
		DeptWarnings:          deptWarnings,
		TokenResults:          make([]diagnoseTokenResult, 0, len(tokens)),
	}

	// If dept has no model limits, no restriction issues possible
	if !dept.ModelLimitsEnabled {
		for _, tk := range tokens {
			resp.TokenResults = append(resp.TokenResults, diagnoseTokenResult{
				TokenId:   tk.Id,
				TokenName: tk.Name,
				TokenGroup: tk.Group,
			})
		}
		if len(resp.DeptWarnings) > 0 {
			resp.HasIssues = true
		}
		common.ApiSuccess(c, resp)
		return
	}

	// Cache group -> enabled models to avoid repeated DB queries
	groupModelsCache := make(map[string][]string)

	for _, tk := range tokens {
		result := diagnoseTokenResult{
			TokenId:    tk.Id,
			TokenName:  tk.Name,
			TokenGroup: tk.Group,
			Warnings:   []diagnoseWarning{},
		}

		// Get group available models (cached)
		groupModels, ok := groupModelsCache[tk.Group]
		if !ok {
			groupModels = model.GetGroupEnabledModels(tk.Group)
			groupModelsCache[tk.Group] = groupModels
		}
		result.GroupAvailModels = groupModels
		groupModelsMap := make(map[string]bool, len(groupModels))
		for _, m := range groupModels {
			groupModelsMap[m] = true
		}

		// Compute effective models (what the token can actually use)
		var effectiveMap map[string]bool
		if tk.ModelLimitsEnabled {
			tokenModels := tk.GetModelLimits()
			result.TokenModelLimits = tokenModels
			// Intersection of dept models and token models
			effectiveMap = make(map[string]bool)
			tokenModelsMap := tk.GetModelLimitsMap()
			for m := range deptModelsMap {
				if tokenModelsMap[m] {
					effectiveMap[m] = true
				}
			}
		} else {
			// Token has no limit, effective = dept models
			effectiveMap = make(map[string]bool)
			for m := range deptModelsMap {
				effectiveMap[m] = true
			}
		}

		effective := make([]string, 0, len(effectiveMap))
		for m := range effectiveMap {
			effective = append(effective, m)
		}
		result.EffectiveModels = effective

		// Warning: token has models outside dept limits
		if tk.ModelLimitsEnabled {
			var exceedsDept []string
			for _, m := range tk.GetModelLimits() {
				if !deptModelsMap[m] {
					exceedsDept = append(exceedsDept, m)
				}
			}
			if len(exceedsDept) > 0 {
				result.Warnings = append(result.Warnings, diagnoseWarning{
					Type:   "token_model_exceeds_dept",
					Models: exceedsDept,
				})
			}
		}

		// Info: token has no model limit but dept does — token is implicitly restricted
		if !tk.ModelLimitsEnabled {
			result.Warnings = append(result.Warnings, diagnoseWarning{
				Type:   "token_no_limit_but_dept_limited",
				Models: deptModels,
			})
		}

		// Warning: empty effective models
		if len(effective) == 0 {
			result.Warnings = append(result.Warnings, diagnoseWarning{
				Type: "no_effective_models",
			})
		}

		// Warning: empty intersection (token + dept both have limits but no overlap)
		if tk.ModelLimitsEnabled && len(effective) == 0 {
			result.Warnings = append(result.Warnings, diagnoseWarning{
				Type: "empty_intersection",
			})
		}

		// Warning: effective models exist but none available in group
		if len(effective) > 0 {
			var effectiveNotInGroup []string
			for m := range effectiveMap {
				if !groupModelsMap[m] {
					effectiveNotInGroup = append(effectiveNotInGroup, m)
				}
			}
			if len(effectiveNotInGroup) == len(effective) {
				result.Warnings = append(result.Warnings, diagnoseWarning{
					Type:   "all_effective_models_unavailable",
					Models: effectiveNotInGroup,
				})
			} else if len(effectiveNotInGroup) > 0 {
				result.Warnings = append(result.Warnings, diagnoseWarning{
					Type:   "some_effective_models_unavailable",
					Models: effectiveNotInGroup,
				})
			}
		}

		if len(result.Warnings) > 0 {
			resp.HasIssues = true
		}
		resp.TokenResults = append(resp.TokenResults, result)
	}

	if len(resp.DeptWarnings) > 0 {
		resp.HasIssues = true
	}

	common.ApiSuccess(c, resp)
}

// DiagnoseAllTokenDepts checks all depts for the current user and returns a summary.
func DiagnoseAllTokenDepts(c *gin.Context) {
	userId := c.GetInt("id")
	depts, _, err := model.GetAllTokenDeptsByUserId(userId, 0, 1000)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	}

	type tokenIssue struct {
		TokenId   int      `json:"token_id"`
		TokenName string   `json:"token_name"`
		TokenGroup string  `json:"token_group"`
		Issues    []string `json:"issues"`
	}

	type deptSummary struct {
		DeptId      int          `json:"dept_id"`
		DeptName    string       `json:"dept_name"`
		DeptModels  []string     `json:"dept_models"`
		DeptIssues  []string     `json:"dept_issues,omitempty"`
		HasIssues   bool         `json:"has_issues"`
		IssueCount  int          `json:"issue_count"`
		TokenIssues []tokenIssue `json:"token_issues,omitempty"`
	}

	results := make([]deptSummary, 0, len(depts))
	groupModelsCache := make(map[string][]string)

	for _, dept := range depts {
		summary := deptSummary{
			DeptId:   dept.Id,
			DeptName: dept.Name,
		}

		// Quota diagnostics
		if dept.QuotaLimit > 0 {
			allDeptsQuotaSum, err := model.GetUserTokenDeptsQuotaSum(userId, 0)
			if err == nil {
				userQuota, err2 := model.GetUserQuota(userId, false)
				if err2 == nil && allDeptsQuotaSum > userQuota {
					summary.DeptIssues = append(summary.DeptIssues, "dept_quota_exceeds_user")
				}
			}
			tokenQuotaSum, err := model.GetTokensRemainQuotaSumByDeptId(dept.Id, 0)
			if err == nil && tokenQuotaSum > dept.QuotaLimit {
				summary.DeptIssues = append(summary.DeptIssues, "token_quota_sum_exceeds_dept")
			}
		}

		if !dept.ModelLimitsEnabled {
			summary.HasIssues = len(summary.DeptIssues) > 0
			results = append(results, summary)
			continue
		}

		deptModels := dept.GetModelLimits()
		summary.DeptModels = deptModels
		deptModelsMap := dept.GetModelLimitsMap()

		tokens, err := model.GetTokensByDeptId(dept.Id, userId)
		if err != nil {
			results = append(results, summary)
			continue
		}

		for _, tk := range tokens {
			groupModels, ok := groupModelsCache[tk.Group]
			if !ok {
				groupModels = model.GetGroupEnabledModels(tk.Group)
				groupModelsCache[tk.Group] = groupModels
			}
			groupModelsMap := make(map[string]bool, len(groupModels))
			for _, m := range groupModels {
				groupModelsMap[m] = true
			}

			var issues []string

			// Check token models exceed dept limits
			if tk.ModelLimitsEnabled {
				var exceedsDept []string
				for _, m := range tk.GetModelLimits() {
					if !deptModelsMap[m] {
						exceedsDept = append(exceedsDept, m)
					}
				}
				if len(exceedsDept) > 0 {
					issues = append(issues, fmt.Sprintf("token_model_exceeds_dept:%s", joinModels(exceedsDept)))
				}
			}

			// Info: token has no model limit but dept does
			if !tk.ModelLimitsEnabled {
				issues = append(issues, fmt.Sprintf("token_no_limit_but_dept_limited:%s", joinModels(deptModels)))
			}

			// Check empty intersection
			if tk.ModelLimitsEnabled {
				hasOverlap := false
				tokenModelsMap := tk.GetModelLimitsMap()
				for m := range deptModelsMap {
					if tokenModelsMap[m] {
						hasOverlap = true
						break
					}
				}
				if !hasOverlap {
					issues = append(issues, "empty_intersection")
				}
			}

			// Check no effective models
			var effectiveMap map[string]bool
			if tk.ModelLimitsEnabled {
				effectiveMap = make(map[string]bool)
				tokenModelsMap := tk.GetModelLimitsMap()
				for m := range deptModelsMap {
					if tokenModelsMap[m] {
						effectiveMap[m] = true
					}
				}
			} else {
				effectiveMap = make(map[string]bool)
				for m := range deptModelsMap {
					effectiveMap[m] = true
				}
			}
			if len(effectiveMap) == 0 && !tk.ModelLimitsEnabled {
				issues = append(issues, "no_effective_models")
			}

			if len(issues) > 0 {
				summary.IssueCount++
				summary.TokenIssues = append(summary.TokenIssues, tokenIssue{
					TokenId:    tk.Id,
					TokenName:  tk.Name,
					TokenGroup: tk.Group,
					Issues:     issues,
				})
			}
		}

		summary.HasIssues = summary.IssueCount > 0 || len(summary.DeptIssues) > 0
		results = append(results, summary)
	}

	common.ApiSuccess(c, results)
}

func joinModels(models []string) string {
	result := ""
	for i, m := range models {
		if i > 0 {
			result += ","
		}
		result += m
	}
	return result
}
