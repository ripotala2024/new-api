package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

// GetTrafficServices 获取命名空间下的 Service 列表
func GetTrafficServices(c *gin.Context) {
	svcs, err := k8s.Client().ListServices(k8s.Namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": svcs})
}
