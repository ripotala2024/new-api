package handler

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

// GetConfig 获取当前面板配置
func GetConfig(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"namespace":      "new-api",
		"traefik_api":    os.Getenv("TRAEFIK_API_URL"),
		"cos_bucket":     os.Getenv("COS_BUCKET"),
		"domain":         os.Getenv("DOMAIN"),
		"panel_version":  os.Getenv("PANEL_VERSION"),
		"orchestrator":   "k3s",
		"kuboard_url":    os.Getenv("KUBOARD_URL"),
	}})
}
