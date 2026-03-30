package k8s

import (
	"io"
	"strings"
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
		if ns != DefaultNamespace {
			t.Errorf("expected namespace %s, got %s", DefaultNamespace, ns)
		}
		return []appsv1.Deployment{
			{ObjectMeta: metav1.ObjectMeta{Name: "new-api"}},
			{ObjectMeta: metav1.ObjectMeta{Name: "redis"}},
		}, nil
	}

	deps, err := Client().ListDeployments(DefaultNamespace)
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

	dep, err := Client().GetDeployment(DefaultNamespace, "new-api")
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

	if err := Client().ScaleDeployment(DefaultNamespace, "new-api", 3); err != nil {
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

	if err := Client().UpdateDeploymentImage(DefaultNamespace, "new-api", "new-api", "new-api:v2"); err != nil {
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

	if err := Client().RollbackDeployment(DefaultNamespace, "new-api"); err != nil {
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

	pods, err := Client().ListPods(DefaultNamespace, map[string]string{"app": "new-api"})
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

// --- Mock 默认返回路径 ---

func TestMockClient_DefaultReturns(t *testing.T) {
	defer ResetClient()
	mock := &MockClient{} // 不设置任何 Func
	SetClient(mock)

	deps, err := Client().ListDeployments("ns")
	if err != nil || deps != nil {
		t.Errorf("ListDeployments default: expected nil,nil got %v,%v", deps, err)
	}

	dep, err := Client().GetDeployment("ns", "x")
	if err != nil || dep != nil {
		t.Errorf("GetDeployment default: expected nil,nil got %v,%v", dep, err)
	}

	if err := Client().ScaleDeployment("ns", "x", 1); err != nil {
		t.Errorf("ScaleDeployment default: expected nil got %v", err)
	}

	if err := Client().UpdateDeploymentImage("ns", "x", "c", "img"); err != nil {
		t.Errorf("UpdateDeploymentImage default: expected nil got %v", err)
	}

	if err := Client().RollbackDeployment("ns", "x"); err != nil {
		t.Errorf("RollbackDeployment default: expected nil got %v", err)
	}

	pods, err := Client().ListPods("ns", nil)
	if err != nil || pods != nil {
		t.Errorf("ListPods default: expected nil,nil got %v,%v", pods, err)
	}

	reader, err := Client().GetPodLogs("ns", "x", nil)
	if err != nil || reader != nil {
		t.Errorf("GetPodLogs default: expected nil,nil got %v,%v", reader, err)
	}

	nodes, err := Client().ListNodes()
	if err != nil || nodes != nil {
		t.Errorf("ListNodes default: expected nil,nil got %v,%v", nodes, err)
	}

	info, err := Client().GetClusterInfo()
	if err != nil || info != nil {
		t.Errorf("GetClusterInfo default: expected nil,nil got %v,%v", info, err)
	}
}

// --- GetPodLogs ---

func TestGetPodLogs(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	logContent := "2024-01-01T00:00:00Z log line\n"
	mock.GetPodLogsFunc = func(ns, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
		if name != "pod-1" {
			t.Errorf("expected pod-1, got %s", name)
		}
		return io.NopCloser(strings.NewReader(logContent)), nil
	}

	reader, err := Client().GetPodLogs(DefaultNamespace, "pod-1", nil)
	if err != nil {
		t.Fatalf("GetPodLogs: %v", err)
	}
	defer reader.Close()

	data, _ := io.ReadAll(reader)
	if string(data) != logContent {
		t.Errorf("expected %q, got %q", logContent, string(data))
	}
}

// --- 单例管理 ---

func TestSetClientAndReset(t *testing.T) {
	defer ResetClient()

	mock1 := &MockClient{}
	mock1.ListNodesFunc = func() ([]corev1.Node, error) {
		return []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "a"}}}, nil
	}
	SetClient(mock1)

	nodes, _ := Client().ListNodes()
	if len(nodes) != 1 || nodes[0].Name != "a" {
		t.Error("mock1 not active")
	}

	// 替换
	mock2 := &MockClient{}
	mock2.ListNodesFunc = func() ([]corev1.Node, error) {
		return []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "b"}}, {ObjectMeta: metav1.ObjectMeta{Name: "c"}}}, nil
	}
	SetClient(mock2)

	nodes, _ = Client().ListNodes()
	if len(nodes) != 2 {
		t.Error("mock2 not active after SetClient")
	}

	// Reset
	ResetClient()
	// 不调用 Client() 因为会尝试连接真实集群
}

func TestListStatefulSets(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.ListStatefulSetsFunc = func(ns string) ([]appsv1.StatefulSet, error) {
		return []appsv1.StatefulSet{
			{ObjectMeta: metav1.ObjectMeta{Name: "postgres", Namespace: ns}},
			{ObjectMeta: metav1.ObjectMeta{Name: "redis", Namespace: ns}},
		}, nil
	}

	sts, err := Client().ListStatefulSets("new-api")
	if err != nil {
		t.Fatalf("ListStatefulSets: %v", err)
	}
	if len(sts) != 2 {
		t.Fatalf("expected 2 statefulsets, got %d", len(sts))
	}
	if sts[0].Name != "postgres" {
		t.Errorf("expected postgres, got %s", sts[0].Name)
	}
}

func TestGetStatefulSet(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.GetStatefulSetFunc = func(ns, name string) (*appsv1.StatefulSet, error) {
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		}, nil
	}

	sts, err := Client().GetStatefulSet("new-api", "postgres")
	if err != nil {
		t.Fatalf("GetStatefulSet: %v", err)
	}
	if sts.Name != "postgres" {
		t.Errorf("expected postgres, got %s", sts.Name)
	}
}

func TestScaleStatefulSet(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	var scaledTo int32
	mock.ScaleStatefulSetFunc = func(ns, name string, replicas int32) error {
		scaledTo = replicas
		return nil
	}

	if err := Client().ScaleStatefulSet("new-api", "postgres", 2); err != nil {
		t.Fatalf("ScaleStatefulSet: %v", err)
	}
	if scaledTo != 2 {
		t.Errorf("expected 2, got %d", scaledTo)
	}
}

func TestNamespaces(t *testing.T) {
	if len(Namespaces) != 3 {
		t.Errorf("expected 3 namespaces, got %d", len(Namespaces))
	}
	if Namespaces[0] != "new-api" {
		t.Errorf("expected first namespace new-api, got %s", Namespaces[0])
	}
}
