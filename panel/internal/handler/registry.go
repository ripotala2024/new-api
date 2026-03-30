package handler

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/QuantumNous/new-api-panel/internal/registry"
	"github.com/gin-gonic/gin"
)

// 三个镜像对应的 deployment 名和容器名
var imageDeploymentMap = map[string]struct {
	Deployment string
	Container  string
}{
	"new-api":       {Deployment: "new-api", Container: "new-api"},
	"new-api-panel": {Deployment: "panel", Container: "panel"},
	"new-api-docs":  {Deployment: "docs", Container: "docs"},
}

// GetRegistryTags 获取指定镜像的版本标签列表
func GetRegistryTags(c *gin.Context) {
	image := c.Query("image")
	if image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image parameter required"})
		return
	}

	cfg, err := registry.LoadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "registry not configured: " + err.Error()})
		return
	}

	tags, err := cfg.ListTags(image)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"image": image,
			"tags":  tags,
		},
	})
}

// GetRegistryCurrentVersions 获取各 deployment 当前运行的镜像版本
func GetRegistryCurrentVersions(c *gin.Context) {
	result := make(map[string]string)

	for imageName, dm := range imageDeploymentMap {
		deploy, err := k8s.Client().GetDeployment(k8s.DefaultNamespace, dm.Deployment)
		if err != nil {
			result[imageName] = "unknown"
			continue
		}
		for _, container := range deploy.Spec.Template.Spec.Containers {
			if container.Name == dm.Container {
				result[imageName] = container.Image
				break
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// getNodeArch 获取集群节点架构
func getNodeArch() string {
	nodes, err := k8s.Client().ListNodes()
	if err != nil || len(nodes) == 0 {
		return ""
	}
	return nodes[0].Status.NodeInfo.Architecture
}

// GetNodePlatform 返回集群节点架构信息
func GetNodePlatform(c *gin.Context) {
	arch := getNodeArch()
	if arch == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法获取节点架构"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"arch": arch}})
}

// RegistryUpgrade 升级指定镜像到目标版本
func RegistryUpgrade(c *gin.Context) {
	var req struct {
		Image string `json:"image" binding:"required"`
		Tag   string `json:"tag" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	dm, ok := imageDeploymentMap[req.Image]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown image: " + req.Image})
		return
	}

	// 平台兼容性检查
	tagPlatform := registry.ExtractPlatformFromTag(req.Tag)
	if tagPlatform != "multi" {
		nodeArch := getNodeArch()
		if nodeArch != "" && !strings.EqualFold(tagPlatform, nodeArch) {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "平台不兼容: 镜像为 " + tagPlatform + "，节点为 " + nodeArch,
			})
			return
		}
	}

	cfg, err := registry.LoadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "registry not configured"})
		return
	}

	fullImage := cfg.URL + "/" + cfg.Namespace + "/" + req.Image + ":" + req.Tag

	if err := k8s.Client().UpdateDeploymentImage(k8s.DefaultNamespace, dm.Deployment, dm.Container, fullImage); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "升级已触发",
		"image":   fullImage,
	})
}

// RestartDeployment 重启指定服务的 deployment
func RestartDeployment(c *gin.Context) {
	var req struct {
		Image string `json:"image" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	dm, ok := imageDeploymentMap[req.Image]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown image: " + req.Image})
		return
	}

	if err := k8s.Client().RollbackDeployment(k8s.DefaultNamespace, dm.Deployment); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "重启已触发",
		"deployment": dm.Deployment,
	})
}
