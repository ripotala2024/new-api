package controller

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// tokenGroupWithCount wraps TokenGroup with an extra token_count field for list responses.
type tokenGroupWithCount struct {
	model.TokenGroup
	TokenCount int64 `json:"token_count"`
}

// GetTokenGroups returns the current user's token groups (paginated), each with token_count.
func GetTokenGroups(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)

	groups, total, err := model.GetAllTokenGroupsByUserId(userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	}

	items := make([]tokenGroupWithCount, 0, len(groups))
	for _, g := range groups {
		cnt, _ := model.CountTokensByGroupId(g.Id)
		items = append(items, tokenGroupWithCount{TokenGroup: *g, TokenCount: cnt})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

// CreateTokenGroup creates a new token group for the current user.
func CreateTokenGroup(c *gin.Context) {
	userId := c.GetInt("id")
	var group model.TokenGroup
	if err := c.ShouldBindJSON(&group); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if group.Name == "" {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNameEmpty)
		return
	}
	if len(group.Name) > 100 {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNameTooLong)
		return
	}
	if group.QuotaLimit < 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaNegative)
		return
	}

	// Check quota constraint: sum of all group quotas must not exceed user quota
	if group.QuotaLimit > 0 {
		if err := checkTokenGroupQuota(userId, 0, group.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaExceedUser)
			return
		}
	}

	// Check name uniqueness per user
	if dup, err := isTokenGroupNameDuplicated(userId, 0, group.Name); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	} else if dup {
		common.ApiErrorI18n(c, i18n.MsgAlreadyExists)
		return
	}

	group.UserId = userId
	if err := group.Insert(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgCreateFailed)
		return
	}
	common.ApiSuccess(c, group)
}

// UpdateTokenGroup updates an existing token group.
func UpdateTokenGroup(c *gin.Context) {
	userId := c.GetInt("id")
	var group model.TokenGroup
	if err := c.ShouldBindJSON(&group); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if group.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	if group.Name == "" {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNameEmpty)
		return
	}
	if len(group.Name) > 100 {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNameTooLong)
		return
	}
	if group.QuotaLimit < 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaNegative)
		return
	}

	// Verify ownership
	existing, err := model.GetTokenGroupByIds(group.Id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNotFound)
		return
	}

	// Check quota constraint (exclude self)
	if group.QuotaLimit > 0 {
		if err := checkTokenGroupQuota(userId, group.Id, group.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaExceedUser)
			return
		}
	}

	// Check name uniqueness per user (exclude self)
	if dup, err := isTokenGroupNameDuplicated(userId, group.Id, group.Name); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	} else if dup {
		common.ApiErrorI18n(c, i18n.MsgAlreadyExists)
		return
	}

	existing.Name = group.Name
	existing.QuotaLimit = group.QuotaLimit
	existing.ModelLimitsEnabled = group.ModelLimitsEnabled
	existing.ModelLimits = group.ModelLimits
	existing.Status = group.Status
	if err := existing.Update(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}
	common.ApiSuccess(c, existing)
}

// DeleteTokenGroup deletes a token group (model.Delete handles unlinking tokens).
func DeleteTokenGroup(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	group, err := model.GetTokenGroupByIds(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNotFound)
		return
	}
	if err := group.Delete(); err != nil {
		common.ApiErrorI18n(c, i18n.MsgDeleteFailed)
		return
	}
	common.ApiSuccess(c, nil)
}

// GetTokenGroupTokens returns the tokens belonging to a specific group, with masked keys.
func GetTokenGroupTokens(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	// Verify ownership
	if _, err := model.GetTokenGroupByIds(id, userId); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNotFound)
		return
	}
	tokens, err := model.GetTokensByGroupId(id, userId)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	}
	common.ApiSuccess(c, buildMaskedTokenResponses(tokens))
}

// updateTokenGroupTokensReq is the request body for UpdateTokenGroupTokens.
type updateTokenGroupTokensReq struct {
	TokenIds []int `json:"token_ids"`
}

// UpdateTokenGroupTokens batch-sets which tokens belong to a group.
func UpdateTokenGroupTokens(c *gin.Context) {
	userId := c.GetInt("id")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}
	// Verify ownership
	if _, err := model.GetTokenGroupByIds(id, userId); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupNotFound)
		return
	}
	var req updateTokenGroupTokensReq
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// Unlink all existing tokens from this group
	if err := model.UnlinkTokensFromGroup(id); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	}

	// Assign specified tokens to this group (only user's own tokens)
	if len(req.TokenIds) > 0 {
		if err := model.AssignTokensToGroup(req.TokenIds, userId, id); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
			return
		}
	}

	// Recalculate used quota
	if err := model.RecalcTokenGroupUsedQuota(id); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	}
	common.ApiSuccess(c, nil)
}

// GetAllTokenGroupsAdmin returns all token groups (admin), with optional user_id filter.
func GetAllTokenGroupsAdmin(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userIdStr := c.Query("user_id")
	userId := 0
	if userIdStr != "" {
		userId, _ = strconv.Atoi(userIdStr)
	}
	groups, total, err := model.GetAllTokenGroups(userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenGroupDbError)
		return
	}

	items := make([]tokenGroupWithCount, 0, len(groups))
	for _, g := range groups {
		cnt, _ := model.CountTokensByGroupId(g.Id)
		items = append(items, tokenGroupWithCount{TokenGroup: *g, TokenCount: cnt})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

// checkTokenGroupQuota verifies that adding newQuota won't exceed the user's total quota.
// Returns a non-nil error when the quota would be exceeded or a DB error occurs.
func checkTokenGroupQuota(userId int, excludeId int, newQuota int) error {
	existingSum, err := model.GetUserTokenGroupsQuotaSum(userId, excludeId)
	if err != nil {
		return err
	}
	userQuota, err := model.GetUserQuota(userId, false)
	if err != nil {
		return err
	}
	if existingSum+newQuota > userQuota {
		return fmt.Errorf("quota exceeded")
	}
	return nil
}

// isTokenGroupNameDuplicated checks if a token group name already exists for the user.
func isTokenGroupNameDuplicated(userId int, excludeId int, name string) (bool, error) {
	return model.IsTokenGroupNameDuplicated(userId, excludeId, name)
}
