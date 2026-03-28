package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

// GetNodes 获取 K8s 节点列表
func GetNodes(c *gin.Context) {
	nodes, err := k8s.Client().ListNodes()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": nodes})
}

// GetSwarmInfo 获取集群信息（保持 API 路径兼容）
func GetSwarmInfo(c *gin.Context) {
	info, err := k8s.Client().GetClusterInfo()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": info})
}
