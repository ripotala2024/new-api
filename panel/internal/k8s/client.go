package k8s

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/kubernetes/scheme"
)

// DefaultNamespace 保持向后兼容
const DefaultNamespace = "new-api"

// Namespaces 是 Panel 监控的 namespace 列表，可通过 PANEL_NAMESPACES 环境变量覆盖
var Namespaces = []string{"new-api", "new-api-tools", "kuboard"}

func init() {
	if env := os.Getenv("PANEL_NAMESPACES"); env != "" {
		Namespaces = strings.Split(env, ",")
	}
}

// ClusterInfo holds basic cluster metadata.
type ClusterInfo struct {
	Version       string `json:"version"`
	NodeCount     int    `json:"node_count"`
	PodCount      int    `json:"pod_count"`
	DeployCount   int    `json:"deploy_count"`
	TotalCPU      int64  `json:"total_cpu"`
	TotalMemoryGB int64  `json:"total_memory_gb"`
}

// K8sAPI defines the operations available on a Kubernetes cluster.
type K8sAPI interface {
	ListDeployments(namespace string) ([]appsv1.Deployment, error)
	GetDeployment(namespace, name string) (*appsv1.Deployment, error)
	ScaleDeployment(namespace, name string, replicas int32) error
	UpdateDeploymentImage(namespace, name, container, image string) error
	RollbackDeployment(namespace, name string) error
	ListPods(namespace string, lbls map[string]string) ([]corev1.Pod, error)
	GetPodLogs(namespace, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error)
	ListNodes() ([]corev1.Node, error)
	GetClusterInfo() (*ClusterInfo, error)
	ListReplicaSets(namespace string, lbls map[string]string) ([]appsv1.ReplicaSet, error)
	ListServices(namespace string) ([]corev1.Service, error)
	ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error)
	GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error)
	ScaleStatefulSet(namespace, name string, replicas int32) error
	ExecInPod(namespace, podName string, command []string) (string, error)
}

// --- singleton ---

var (
	clientOnce sync.Once
	clientInst K8sAPI
	clientMu   sync.Mutex
)

// Client returns the singleton K8sAPI instance.
func Client() K8sAPI {
	clientMu.Lock()
	defer clientMu.Unlock()
	if clientInst != nil {
		return clientInst
	}
	clientOnce.Do(func() {
		clientInst = mustNewRealClient()
	})
	return clientInst
}

// SetClient replaces the singleton (for testing).
func SetClient(c K8sAPI) {
	clientMu.Lock()
	defer clientMu.Unlock()
	clientInst = c
}

// ResetClient clears the singleton (for testing teardown).
func ResetClient() {
	clientMu.Lock()
	defer clientMu.Unlock()
	clientInst = nil
	clientOnce = sync.Once{}
}

// --- RealClient ---

// RealClient wraps a kubernetes.Clientset.
type RealClient struct {
	cs  *kubernetes.Clientset
	cfg *rest.Config
}

func mustNewRealClient() *RealClient {
	cfg, err := buildConfig()
	if err != nil {
		panic(fmt.Sprintf("k8s: failed to build config: %v", err))
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		panic(fmt.Sprintf("k8s: failed to create clientset: %v", err))
	}
	return &RealClient{cs: cs, cfg: cfg}
}

func buildConfig() (*rest.Config, error) {
	// InCluster first
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}
	// Fallback to kubeconfig
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		home, _ := os.UserHomeDir()
		kubeconfig = filepath.Join(home, ".kube", "config")
	}
	return clientcmd.BuildConfigFromFlags("", kubeconfig)
}

func (r *RealClient) ListDeployments(namespace string) ([]appsv1.Deployment, error) {
	list, err := r.cs.AppsV1().Deployments(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) GetDeployment(namespace, name string) (*appsv1.Deployment, error) {
	return r.cs.AppsV1().Deployments(namespace).Get(context.TODO(), name, metav1.GetOptions{})
}

func (r *RealClient) ScaleDeployment(namespace, name string, replicas int32) error {
	scale, err := r.cs.AppsV1().Deployments(namespace).GetScale(context.TODO(), name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	scale.Spec.Replicas = replicas
	_, err = r.cs.AppsV1().Deployments(namespace).UpdateScale(context.TODO(), name, scale, metav1.UpdateOptions{})
	return err
}

func (r *RealClient) UpdateDeploymentImage(namespace, name, container, image string) error {
	deploy, err := r.GetDeployment(namespace, name)
	if err != nil {
		return err
	}
	found := false
	for i := range deploy.Spec.Template.Spec.Containers {
		if deploy.Spec.Template.Spec.Containers[i].Name == container {
			deploy.Spec.Template.Spec.Containers[i].Image = image
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("container %q not found in deployment %s/%s", container, namespace, name)
	}
	_, err = r.cs.AppsV1().Deployments(namespace).Update(context.TODO(), deploy, metav1.UpdateOptions{})
	return err
}

func (r *RealClient) RollbackDeployment(namespace, name string) error {
	// Patch the pod template annotation to trigger a rollout restart,
	// equivalent to `kubectl rollout restart deployment/<name>`.
	patch := fmt.Sprintf(
		`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"%s"}}}}}`,
		time.Now().Format(time.RFC3339),
	)
	_, err := r.cs.AppsV1().Deployments(namespace).Patch(
		context.TODO(), name, types.StrategicMergePatchType, []byte(patch), metav1.PatchOptions{},
	)
	return err
}

func (r *RealClient) ListPods(namespace string, lbls map[string]string) ([]corev1.Pod, error) {
	opts := metav1.ListOptions{}
	if len(lbls) > 0 {
		opts.LabelSelector = labels.Set(lbls).String()
	}
	list, err := r.cs.CoreV1().Pods(namespace).List(context.TODO(), opts)
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) GetPodLogs(namespace, name string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
	return r.cs.CoreV1().Pods(namespace).GetLogs(name, opts).Stream(context.TODO())
}

func (r *RealClient) ListNodes() ([]corev1.Node, error) {
	list, err := r.cs.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) GetClusterInfo() (*ClusterInfo, error) {
	sv, err := r.cs.Discovery().ServerVersion()
	if err != nil {
		return nil, err
	}
	nodes, err := r.ListNodes()
	if err != nil {
		return nil, err
	}
	pods, err := r.ListPods(DefaultNamespace, nil)
	if err != nil {
		return nil, err
	}
	deploys, err := r.ListDeployments(DefaultNamespace)
	if err != nil {
		return nil, err
	}

	var totalCPU int64
	var totalMemBytes int64
	for _, n := range nodes {
		totalCPU += n.Status.Capacity.Cpu().Value()
		totalMemBytes += n.Status.Capacity.Memory().Value()
	}

	return &ClusterInfo{
		Version:       sv.GitVersion,
		NodeCount:     len(nodes),
		PodCount:      len(pods),
		DeployCount:   len(deploys),
		TotalCPU:      totalCPU,
		TotalMemoryGB: totalMemBytes / 1024 / 1024 / 1024,
	}, nil
}

func (r *RealClient) ListReplicaSets(namespace string, lbls map[string]string) ([]appsv1.ReplicaSet, error) {
	opts := metav1.ListOptions{}
	if len(lbls) > 0 {
		opts.LabelSelector = labels.Set(lbls).String()
	}
	list, err := r.cs.AppsV1().ReplicaSets(namespace).List(context.TODO(), opts)
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) ListServices(namespace string) ([]corev1.Service, error) {
	list, err := r.cs.CoreV1().Services(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error) {
	list, err := r.cs.AppsV1().StatefulSets(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error) {
	return r.cs.AppsV1().StatefulSets(namespace).Get(context.TODO(), name, metav1.GetOptions{})
}

func (r *RealClient) ScaleStatefulSet(namespace, name string, replicas int32) error {
	patch := fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas)
	_, err := r.cs.AppsV1().StatefulSets(namespace).Patch(
		context.TODO(), name, types.MergePatchType, []byte(patch), metav1.PatchOptions{},
	)
	return err
}

func (r *RealClient) ExecInPod(namespace, podName string, command []string) (string, error) {
	req := r.cs.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(podName).
		Namespace(namespace).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Command: command,
			Stdout:  true,
			Stderr:  true,
		}, scheme.ParameterCodec)

	exec, err := remotecommand.NewSPDYExecutor(r.cfg, "POST", req.URL())
	if err != nil {
		return "", fmt.Errorf("create executor: %w", err)
	}

	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		return "", fmt.Errorf("exec in pod %s: %w (stderr: %s)", podName, err, stderr.String())
	}
	return stdout.String(), nil
}