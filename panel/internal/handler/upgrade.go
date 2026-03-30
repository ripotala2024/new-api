package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

// UpgradeService 触发滚动升级
func UpgradeService(c *gin.Context) {
	var req struct {
		Image     string `json:"image" form:"image"`
		Container string `json:"container" form:"container"`
	}
	if err := c.ShouldBind(&req); err != nil || req.Image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image required"})
		return
	}
	if req.Container == "" {
		req.Container = "new-api"
	}
	if err := k8s.Client().UpdateDeploymentImage(k8s.DefaultNamespace, "new-api", req.Container, req.Image); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "upgrade triggered", "image": req.Image})
}

// RollbackService 回滚 Deployment
func RollbackService(c *gin.Context) {
	if err := k8s.Client().RollbackDeployment(k8s.DefaultNamespace, "new-api"); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "rollback triggered"})
}
