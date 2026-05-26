package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// SqlIPWhitelist SQL 执行接口的全局 IP 白名单中间件（fail-closed）。
// - SqlExecEnabled=false → 一律 403
// - 白名单为空 → 一律 403
// - 其他情况：c.ClientIP() 必须命中 SqlExecGlobalAllowedIPs 中的某条 CIDR
func SqlIPWhitelist() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !system_setting.SqlExecEnabled {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "feature_disabled",
				"message": "sql exec is disabled",
			})
			return
		}
		whitelist := system_setting.SqlExecGlobalAllowedIPs
		if len(whitelist) == 0 {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "ip_forbidden",
				"message": "global ip whitelist is empty",
			})
			return
		}
		ip := common.ParseIP(c.ClientIP())
		if ip == nil || !common.IsIpInCIDRList(ip, whitelist) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "ip_forbidden",
				"message": "client ip not in global whitelist",
			})
			return
		}
		c.Next()
	}
}
