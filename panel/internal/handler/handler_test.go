package handler

import (
	"encoding/json"
	"errors"
	"io"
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
	api.GET("/logs/:name", GetServiceLogs)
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

// --- 错误场景 ---

func TestGetServices_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.ListDeploymentsFunc = func(ns string) ([]appsv1.Deployment, error) {
		return nil, errors.New("connection refused")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/services", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetServiceTasks_DeploymentError(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.GetDeploymentFunc = func(ns, name string) (*appsv1.Deployment, error) {
		return nil, errors.New("not found")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/services/nonexist/tasks", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetServiceTasks_PodsError(t *testing.T) {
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
		return nil, errors.New("timeout")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/services/new-api/tasks", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestScaleService_InvalidReplicas(t *testing.T) {
	defer k8s.ResetClient()
	setupK8sMock()

	r := setupRouter()

	// 超出范围
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/services/new-api/scale", strings.NewReader(`{"replicas":99}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("expected 400 for replicas=99, got %d", w.Code)
	}

	// 负数
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("POST", "/api/services/new-api/scale", strings.NewReader(`{"replicas":-1}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("expected 400 for replicas=-1, got %d", w.Code)
	}
}

func TestScaleService_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.ScaleDeploymentFunc = func(ns, name string, replicas int32) error {
		return errors.New("scale failed")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/services/new-api/scale", strings.NewReader(`{"replicas":2}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestUpgradeService_NoImage(t *testing.T) {
	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/upgrade", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 400 {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestUpgradeService_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.UpdateDeploymentImageFunc = func(ns, name, container, image string) error {
		return errors.New("image pull failed")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/upgrade", strings.NewReader(`{"image":"bad:image"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestUpgradeService_DefaultContainer(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	var gotContainer string
	mock.UpdateDeploymentImageFunc = func(ns, name, container, image string) error {
		gotContainer = container
		return nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/upgrade", strings.NewReader(`{"image":"new-api:v3"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if gotContainer != "new-api" {
		t.Errorf("expected default container new-api, got %s", gotContainer)
	}
}

func TestRollbackService_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.RollbackDeploymentFunc = func(ns, name string) error {
		return errors.New("no revision found")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/rollback", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetNodes_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.ListNodesFunc = func() ([]corev1.Node, error) {
		return nil, errors.New("forbidden")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/nodes", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetClusterInfo_Error(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.GetClusterInfoFunc = func() (*k8s.ClusterInfo, error) {
		return nil, errors.New("unreachable")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/cluster/info", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetServiceLogs_NoPods(t *testing.T) {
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
		return []corev1.Pod{}, nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/logs/new-api", nil)
	r.ServeHTTP(w, req)

	if w.Code != 404 {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestGetServiceLogs_Success(t *testing.T) {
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
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api-pod-1"}},
		}, nil
	}
	mock.GetPodLogsFunc = func(ns, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("2024-01-01 log line 1\n2024-01-01 log line 2\n")), nil
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/logs/new-api", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["data"] == nil {
		t.Error("expected log data in response")
	}
}

func TestGetServiceLogs_DeploymentError(t *testing.T) {
	defer k8s.ResetClient()
	mock := setupK8sMock()
	mock.GetDeploymentFunc = func(ns, name string) (*appsv1.Deployment, error) {
		return nil, errors.New("not found")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/logs/nonexist", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}

func TestGetServiceLogs_LogError(t *testing.T) {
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
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api-pod-1"}},
		}, nil
	}
	mock.GetPodLogsFunc = func(ns, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
		return nil, errors.New("log stream error")
	}

	r := setupRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/logs/new-api", nil)
	r.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Fatalf("expected 500, got %d", w.Code)
	}
}
