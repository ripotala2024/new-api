package handler

import (
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
)

// GetServiceLogs 获取 Pod 日志（支持 SSE 流式）
func GetServiceLogs(c *gin.Context) {
	name := c.Param("name")
	follow := c.DefaultQuery("follow", "false") == "true"
	tailStr := c.DefaultQuery("tail", "100")

	var tailLines int64 = 100
	if _, err := fmt.Sscanf(tailStr, "%d", &tailLines); err != nil {
		tailLines = 100
	}

	// 找到 deployment 下的第一个 pod
	deploy, err := k8s.Client().GetDeployment(k8s.DefaultNamespace, name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	pods, err := k8s.Client().ListPods(k8s.DefaultNamespace, deploy.Spec.Selector.MatchLabels)
	if err != nil || len(pods) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no pods found"})
		return
	}

	opts := &corev1.PodLogOptions{
		Follow:     follow,
		TailLines:  &tailLines,
		Timestamps: true,
	}

	reader, err := k8s.Client().GetPodLogs(k8s.DefaultNamespace, pods[0].Name, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer reader.Close()

	if follow {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		buf := make([]byte, 4096)
		for {
			n, err := reader.Read(buf)
			if n > 0 {
				c.Writer.Write([]byte("data: "))
				c.Writer.Write(buf[:n])
				c.Writer.Write([]byte("\n\n"))
				c.Writer.Flush()
			}
			if err != nil {
				break
			}
		}
	} else {
		data, _ := io.ReadAll(reader)
		c.JSON(http.StatusOK, gin.H{"data": string(data)})
	}
}
