package handler

import (
	"net/http"
	"sort"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

type versionEntry struct {
	Version  string `json:"version"`
	Image    string `json:"image"`
	Date     string `json:"date"`
	Revision string `json:"revision"`
	Active   bool   `json:"active"`
}

// GetVersions 从 deployment 和 replicaset 历史获取版本信息
func GetVersions(c *gin.Context) {
	deploy, err := k8s.Client().GetDeployment(k8s.DefaultNamespace, "new-api")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	currentImage := deploy.Spec.Template.Spec.Containers[0].Image

	rsList, err := k8s.Client().ListReplicaSets(k8s.DefaultNamespace, map[string]string{"app": "new-api"})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var versions []versionEntry
	for _, rs := range rsList {
		if len(rs.Spec.Template.Spec.Containers) == 0 {
			continue
		}
		img := rs.Spec.Template.Spec.Containers[0].Image
		rev := rs.Annotations["deployment.kubernetes.io/revision"]
		versions = append(versions, versionEntry{
			Version:  img,
			Image:    img,
			Date:     rs.CreationTimestamp.Format("2006-01-02 15:04:05"),
			Revision: rev,
			Active:   img == currentImage && *rs.Spec.Replicas > 0,
		})
	}

	sort.Slice(versions, func(i, j int) bool {
		return versions[i].Revision > versions[j].Revision
	})

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"latest":   currentImage,
			"versions": versions,
		},
	})
}
