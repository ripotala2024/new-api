package k8s

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func setupMock() *MockClient {
	mock := &MockClient{}
	SetClient(mock)
	return mock
}

func TestListDeployments(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.ListDeploymentsFunc = func(ns string) ([]appsv1.Deployment, error) {
		if ns != Namespace {
			t.Errorf("expected namespace %s, got %s", Namespace, ns)
		}
		return []appsv1.Deployment{
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api"}},
			{ObjectMeta: metav1.ObjectMeta{Name: "redis"}},
		}, nil
	}

	deps, err := Client().ListDeployments(Namespace)
	if err != nil {
		t.Fatalf("ListDeployments: %v", err)
	}
	if len(deps) != 2 {
		t.Fatalf("expected 2 deployments, got %d", len(deps))
	}
	if deps[0].Name != "new-api" {
		t.Errorf("expected new-api, got %s", deps[0].Name)
	}
}

func TestGetDeployment(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.GetDeploymentFunc = func(ns, name string) (*appsv1.Deployment, error) {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		}, nil
	}

	dep, err := Client().GetDeployment(Namespace, "new-api")
	if err != nil {
		t.Fatalf("GetDeployment: %v", err)
	}
	if dep.Name != "new-api" {
		t.Errorf("expected new-api, got %s", dep.Name)
	}
}

func TestScaleDeployment(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	var scaledTo int32
	mock.ScaleDeploymentFunc = func(ns, name string, replicas int32) error {
		scaledTo = replicas
		return nil
	}

	if err := Client().ScaleDeployment(Namespace, "new-api", 3); err != nil {
		t.Fatalf("ScaleDeployment: %v", err)
	}
	if scaledTo != 3 {
		t.Errorf("expected 3, got %d", scaledTo)
	}
}

func TestUpdateDeploymentImage(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	var updatedImage string
	mock.UpdateDeploymentImageFunc = func(ns, name, container, image string) error {
		updatedImage = image
		return nil
	}

	if err := Client().UpdateDeploymentImage(Namespace, "new-api", "new-api", "new-api:v2"); err != nil {
		t.Fatalf("UpdateDeploymentImage: %v", err)
	}
	if updatedImage != "new-api:v2" {
		t.Errorf("expected new-api:v2, got %s", updatedImage)
	}
}

func TestRollbackDeployment(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	called := false
	mock.RollbackDeploymentFunc = func(ns, name string) error {
		called = true
		if name != "new-api" {
			t.Errorf("expected new-api, got %s", name)
		}
		return nil
	}

	if err := Client().RollbackDeployment(Namespace, "new-api"); err != nil {
		t.Fatalf("RollbackDeployment: %v", err)
	}
	if !called {
		t.Error("RollbackDeployment was not called")
	}
}

func TestListPods(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.ListPodsFunc = func(ns string, lbls map[string]string) ([]corev1.Pod, error) {
		return []corev1.Pod{
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api-abc123"}},
		}, nil
	}

	pods, err := Client().ListPods(Namespace, map[string]string{"app": "new-api"})
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	if len(pods) != 1 {
		t.Fatalf("expected 1 pod, got %d", len(pods))
	}
}

func TestListNodes(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.ListNodesFunc = func() ([]corev1.Node, error) {
		return []corev1.Node{
			{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}},
			{ObjectMeta: metav1.ObjectMeta{Name: "node-2"}},
		}, nil
	}

	nodes, err := Client().ListNodes()
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(nodes))
	}
}

func TestGetClusterInfo(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.GetClusterInfoFunc = func() (*ClusterInfo, error) {
		return &ClusterInfo{Version: "v1.28.0", NodeCount: 3}, nil
	}

	info, err := Client().GetClusterInfo()
	if err != nil {
		t.Fatalf("GetClusterInfo: %v", err)
	}
	if info.Version != "v1.28.0" {
		t.Errorf("expected v1.28.0, got %s", info.Version)
	}
	if info.NodeCount != 3 {
		t.Errorf("expected 3 nodes, got %d", info.NodeCount)
	}
}
