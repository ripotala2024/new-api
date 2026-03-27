package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api-panel/internal/auth"
	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func init() {
	gin.SetMode(gin.TestMode)
	auth.InitJWT("test-secret")
	hash, _ := auth.HashPassword("test")
	auth.InitAdmin(hash)
}

func setupRouter() *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.GET("/services", GetServices)
	api.GET("/services/:name/tasks", GetServiceTasks)
	api.POST("/services/:name/scale", ScaleService)
	api.POST("/upgrade", UpgradeService)
	api.POST("/rollback", RollbackService)
	api.GET("/nodes", GetNodes)
	api.GET("/cluster/info", GetSwarmInfo)
	api.GET("/config", GetConfig)
	return r
}

func setupK8sMock() *k8s.MockClient {
	mock := &k8s.MockClient{}
	k8s.SetClient(mock)
	return mock
}

func TestGetServices(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.ListDeploymentsFunc = func(ns string) ([]appsv1.Deployment, error) {
		return []appsv1.Deployment{
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api"}},
		}, nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/services", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) != 1 {
		t.Fatalf("expected 1 service, got %d", len(data))
	}
}

func TestGetServiceTasks(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.GetDeploymentFunc = func(ns, name string) (*appsv1.Deployment, error) {
		return &appsv1.Deployment{
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "new-api"},
				},
			},
		}, nil
	}
	mock.ListPodsFunc = func(ns string, lbls map[string]string) ([]corev1.Pod, error) {
		return []corev1.Pod{
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api-abc"}},
		}, nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/services/new-api/tasks", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestScaleService(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	var scaledTo int32
	mock.ScaleDeploymentFunc = func(ns, name string, replicas int32) error {
		scaledTo = replicas
		return nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/services/new-api/scale", strings.NewReader(`{"replicas":3}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if scaledTo != 3 {
		t.Errorf("expected scale to 3, got %d", scaledTo)
	}
}

func TestUpgradeService(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	var updatedImage string
	mock.UpdateDeploymentImageFunc = func(ns, name, container, image string) error {
		updatedImage = image
		return nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/upgrade", strings.NewReader(`{"image":"new-api:v2"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if updatedImage != "new-api:v2" {
		t.Errorf("expected new-api:v2, got %s", updatedImage)
	}
}

func TestRollbackService(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	called := false
	mock.RollbackDeploymentFunc = func(ns, name string) error {
		called = true
		return nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/rollback", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !called {
		t.Error("rollback was not called")
	}
}

func TestGetNodes(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.ListNodesFunc = func() ([]corev1.Node, error) {
		return []corev1.Node{
			{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}},
		}, nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/nodes", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestGetClusterInfo(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.GetClusterInfoFunc = func() (*k8s.ClusterInfo, error) {
		return &k8s.ClusterInfo{Version: "v1.28.0", NodeCount: 2}, nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/cluster/info", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestGetConfig(t *testing.T) {
	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/config", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["orchestrator"] != "k3s" {
		t.Errorf("expected orchestrator=k3s, got %v", data["orchestrator"])
	}
}
