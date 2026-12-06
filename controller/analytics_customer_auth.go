package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// AuthorizeAnalyticsSelfRanking authorizes the exact same role and PAT scope
// as the source's self ranking API, without querying logs or returning
// profile data. It must remain behind UserAuth and the usage:read rule.
func AuthorizeAnalyticsSelfRanking(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, role := c.GetInt("id"), c.GetInt("role")
	if id <= 0 || !common.IsValidateRole(role) || role < common.RoleCommonUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"), gin.H{"code": "AUTH_INSUFFICIENT_PRIVILEGE"})
		return
	}
	// The source middleware validates PAT UID binding. Apply the same binding
	// to a dashboard JWT when a caller supplies it.
	if raw := strings.TrimSpace(c.GetHeader("New-Api-User")); raw != "" {
		uid, err := strconv.Atoi(raw)
		if err != nil || uid != id {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"), gin.H{"code": "ACCESS_TOKEN_USER_MISMATCH"})
			return
		}
	}
	common.ApiSuccess(c, gin.H{
		"id": id, "role": role, "status": common.UserStatusEnabled, "authorization": "self-ranking:v1",
	})
}
