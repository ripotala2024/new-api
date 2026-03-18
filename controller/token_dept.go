package controller

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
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

	if dept.QuotaLimit > 0 {
		if err := checkTokenDeptQuota(userId, 0, dept.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaExceedUser)
			return
		}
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

	if dept.QuotaLimit > 0 {
		if err := checkTokenDeptQuota(userId, dept.Id, dept.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaExceedUser)
			return
		}
	}

	if dup, err := isTokenDeptNameDuplicated(userId, dept.Id, dept.Name); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
	} else if dup {
		common.ApiErrorI18n(c, i18n.MsgAlreadyExists)
		return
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

	if err := model.RecalcTokenDeptUsedQuota(id); err != nil {
		common.ApiErrorI18n(c, i18n.MsgTokenDeptDbError)
		return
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

func checkTokenDeptQuota(userId int, excludeId int, newQuota int) error {
	existingSum, err := model.GetUserTokenDeptsQuotaSum(userId, excludeId)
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

func isTokenDeptNameDuplicated(userId int, excludeId int, name string) (bool, error) {
	return model.IsTokenDeptNameDuplicated(userId, excludeId, name)
}
