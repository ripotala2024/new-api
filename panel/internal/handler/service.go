package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
)

// ServiceItem 统一服务视图，兼容 Deployment 和 StatefulSet
type ServiceItem struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"` // "Deployment" | "StatefulSet"
	Replicas  int32  `json:"replicas"`
	Ready     int32  `json:"ready"`
	Image     string `json:"image"`
}

// GetServices 获取所有 Namespace 下的 Deployment + StatefulSet
func GetServices(c *gin.Context) {
	var items []ServiceItem
	client := k8s.Client()

	for _, ns := range k8s.Namespaces {
		// Deployments
		deps, err := client.ListDeployments(ns)
		if err != nil {
			continue
		}
		for _, d := range deps {
			var ready int32
			if d.Status.ReadyReplicas > 0 {
				ready = d.Status.ReadyReplicas
			}
			image := ""
			if len(d.Spec.Template.Spec.Containers) > 0 {
				image = d.Spec.Template.Spec.Containers[0].Image
			}
			replicas := int32(1)
			if d.Spec.Replicas != nil {
				replicas = *d.Spec.Replicas
			}
			items = append(items, ServiceItem{
				Name:      d.Name,
				Namespace: d.Namespace,
				Kind:      "Deployment",
				Replicas:  replicas,
				Ready:     ready,
				Image:     image,
			})
		}

		// StatefulSets
		stss, err := client.ListStatefulSets(ns)
		if err != nil {
			continue
		}
		for _, s := range stss {
			var ready int32
			if s.Status.ReadyReplicas > 0 {
				ready = s.Status.ReadyReplicas
			}
			image := ""
			if len(s.Spec.Template.Spec.Containers) > 0 {
				image = s.Spec.Template.Spec.Containers[0].Image
			}
			replicas := int32(1)
			if s.Spec.Replicas != nil {
				replicas = *s.Spec.Replicas
			}
			items = append(items, ServiceItem{
				Name:      s.Name,
				Namespace: s.Namespace,
				Kind:      "StatefulSet",
				Replicas:  replicas,
				Ready:     ready,
				Image:     image,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"data": items})
}

// GetServiceTasks 获取 Deployment 或 StatefulSet 下的 Pod 列表
func GetServiceTasks(c *gin.Context) {
	name := c.Param("name")
	ns := c.DefaultQuery("namespace", k8s.DefaultNamespace)
	kind := c.DefaultQuery("kind", "Deployment")
	client := k8s.Client()

	var lbls map[string]string
	switch kind {
	case "StatefulSet":
		sts, err := client.GetStatefulSet(ns, name)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		lbls = sts.Spec.Selector.MatchLabels
	default:
		deploy, err := client.GetDeployment(ns, name)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		lbls = deploy.Spec.Selector.MatchLabels
	}

	pods, err := client.ListPods(ns, lbls)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pods})
}

// ScaleService 调整 Deployment 或 StatefulSet 副本数
func ScaleService(c *gin.Context) {
	name := c.Param("name")
	ns := c.DefaultQuery("namespace", k8s.DefaultNamespace)
	kind := c.DefaultQuery("kind", "Deployment")
	var req struct {
		Replicas int32 `json:"replicas" form:"replicas"`
	}
	if err := c.ShouldBind(&req); err != nil || req.Replicas < 0 || req.Replicas > 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid replicas (0-10)"})
		return
	}

	var err error
	switch kind {
	case "StatefulSet":
		err = k8s.Client().ScaleStatefulSet(ns, name, req.Replicas)
	default:
		err = k8s.Client().ScaleDeployment(ns, name, req.Replicas)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "scaled", "replicas": req.Replicas})
}
