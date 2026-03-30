package k8s

import (
	"io"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// MockClient implements K8sAPI with pluggable function fields for testing.
type MockClient struct {
	ListDeploymentsFunc      func(namespace string) ([]appsv1.Deployment, error)
	GetDeploymentFunc        func(namespace, name string) (*appsv1.Deployment, error)
	ScaleDeploymentFunc      func(namespace, name string, replicas int32) error
	UpdateDeploymentImageFunc func(namespace, name, container, image string) error
	RollbackDeploymentFunc   func(namespace, name string) error
	ListPodsFunc             func(namespace string, lbls map[string]string) ([]corev1.Pod, error)
	GetPodLogsFunc           func(namespace, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error)
	ListNodesFunc            func() ([]corev1.Node, error)
	GetClusterInfoFunc       func() (*ClusterInfo, error)
	ListReplicaSetsFunc      func(namespace string, lbls map[string]string) ([]appsv1.ReplicaSet, error)
	ListServicesFunc         func(namespace string) ([]corev1.Service, error)
	ListStatefulSetsFunc     func(namespace string) ([]appsv1.StatefulSet, error)
	GetStatefulSetFunc       func(namespace, name string) (*appsv1.StatefulSet, error)
	ScaleStatefulSetFunc     func(namespace, name string, replicas int32) error
	ExecInPodFunc            func(namespace, podName string, command []string) (string, error)
}

func (m *MockClient) ListDeployments(namespace string) ([]appsv1.Deployment, error) {
	if m.ListDeploymentsFunc != nil {
		return m.ListDeploymentsFunc(namespace)
	}
	return nil, nil
}

func (m *MockClient) GetDeployment(namespace, name string) (*appsv1.Deployment, error) {
	if m.GetDeploymentFunc != nil {
		return m.GetDeploymentFunc(namespace, name)
	}
	return nil, nil
}

func (m *MockClient) ScaleDeployment(namespace, name string, replicas int32) error {
	if m.ScaleDeploymentFunc != nil {
		return m.ScaleDeploymentFunc(namespace, name, replicas)
	}
	return nil
}

func (m *MockClient) UpdateDeploymentImage(namespace, name, container, image string) error {
	if m.UpdateDeploymentImageFunc != nil {
		return m.UpdateDeploymentImageFunc(namespace, name, container, image)
	}
	return nil
}

func (m *MockClient) RollbackDeployment(namespace, name string) error {
	if m.RollbackDeploymentFunc != nil {
		return m.RollbackDeploymentFunc(namespace, name)
	}
	return nil
}

func (m *MockClient) ListPods(namespace string, lbls map[string]string) ([]corev1.Pod, error) {
	if m.ListPodsFunc != nil {
		return m.ListPodsFunc(namespace, lbls)
	}
	return nil, nil
}

func (m *MockClient) GetPodLogs(namespace, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
	if m.GetPodLogsFunc != nil {
		return m.GetPodLogsFunc(namespace, name, opts)
	}
	return nil, nil
}

func (m *MockClient) ListNodes() ([]corev1.Node, error) {
	if m.ListNodesFunc != nil {
		return m.ListNodesFunc()
	}
	return nil, nil
}

func (m *MockClient) GetClusterInfo() (*ClusterInfo, error) {
	if m.GetClusterInfoFunc != nil {
		return m.GetClusterInfoFunc()
	}
	return nil, nil
}

func (m *MockClient) ListReplicaSets(namespace string, lbls map[string]string) ([]appsv1.ReplicaSet, error) {
	if m.ListReplicaSetsFunc != nil {
		return m.ListReplicaSetsFunc(namespace, lbls)
	}
	return nil, nil
}

func (m *MockClient) ListServices(namespace string) ([]corev1.Service, error) {
	if m.ListServicesFunc != nil {
		return m.ListServicesFunc(namespace)
	}
	return nil, nil
}

func (m *MockClient) ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error) {
	if m.ListStatefulSetsFunc != nil {
		return m.ListStatefulSetsFunc(namespace)
	}
	return nil, nil
}

func (m *MockClient) GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error) {
	if m.GetStatefulSetFunc != nil {
		return m.GetStatefulSetFunc(namespace, name)
	}
	return nil, nil
}

func (m *MockClient) ScaleStatefulSet(namespace, name string, replicas int32) error {
	if m.ScaleStatefulSetFunc != nil {
		return m.ScaleStatefulSetFunc(namespace, name, replicas)
	}
	return nil
}

func (m *MockClient) ExecInPod(namespace, podName string, command []string) (string, error) {
	if m.ExecInPodFunc != nil {
		return m.ExecInPodFunc(namespace, podName, command)
	}
	return "", nil
}
