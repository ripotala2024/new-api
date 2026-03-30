package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

// GetServices 获取所有 Deployment
func GetServices(c *gin.Context) {
	deployments, err := k8s.Client().ListDeployments(k8s.DefaultNamespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": deployments})
}

// GetServiceTasks 获取 Deployment 下的 Pod 列表
func GetServiceTasks(c *gin.Context) {
	name := c.Param("name")
	deploy, err := k8s.Client().GetDeployment(k8s.DefaultNamespace, name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	pods, err := k8s.Client().ListPods(k8s.DefaultNamespace, deploy.Spec.Selector.MatchLabels)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pods})
}

// ScaleService 调整 Deployment 副本数
func ScaleService(c *gin.Context) {
	name := c.Param("name")
	var req struct {
		Replicas int32 `json:"replicas" form:"replicas"`
	}
	if err := c.ShouldBind(&req); err != nil || req.Replicas < 0 || req.Replicas > 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid replicas (0-10)"})
		return
	}
	if err := k8s.Client().ScaleDeployment(k8s.DefaultNamespace, name, req.Replicas); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "scaled", "replicas": req.Replicas})
}
