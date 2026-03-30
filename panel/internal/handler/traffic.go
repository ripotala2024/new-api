package handler

import (
	"bufio"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
)

// GetTrafficServices 获取命名空间下的 Service 列表
func GetTrafficServices(c *gin.Context) {
	svcs, err := k8s.Client().ListServices(k8s.DefaultNamespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": svcs})
}

// --- Traffic Stats ---

type PodNetStats struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Connections int    `json:"connections"`
	RxBytes     uint64 `json:"rxBytes"`
	TxBytes     uint64 `json:"txBytes"`
	Error       string `json:"error,omitempty"`
}

type ServiceStats struct {
	Name             string        `json:"name"`
	Type             string        `json:"type"`
	ClusterIP        string        `json:"clusterIP"`
	Ports            []PortInfo    `json:"ports"`
	TotalConnections int           `json:"totalConnections"`
	TotalRxBytes     uint64        `json:"totalRxBytes"`
	TotalTxBytes     uint64        `json:"totalTxBytes"`
	Pods             []PodNetStats `json:"pods"`
}

type PortInfo struct {
	Port       int32  `json:"port"`
	TargetPort int32  `json:"targetPort"`
	NodePort   int32  `json:"nodePort,omitempty"`
	Protocol   string `json:"protocol"`
}

type TrafficStatsResponse struct {
	Services  []ServiceStats `json:"services"`
	Timestamp string         `json:"timestamp"`
}

// GetTrafficStats 获取所有 Service 及其 Pod 的连接数和流量统计
func GetTrafficStats(c *gin.Context) {
	client := k8s.Client()

	svcs, err := client.ListServices(k8s.DefaultNamespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var result []ServiceStats
	for _, svc := range svcs {
		ss := ServiceStats{
			Name:      svc.Name,
			Type:      string(svc.Spec.Type),
			ClusterIP: svc.Spec.ClusterIP,
		}
		for _, p := range svc.Spec.Ports {
			ss.Ports = append(ss.Ports, PortInfo{
				Port:       p.Port,
				TargetPort: p.TargetPort.IntVal,
				NodePort:   p.NodePort,
				Protocol:   string(p.Protocol),
			})
		}

		// 用 Service selector 找关联的 Pod
		selector := svc.Spec.Selector
		if len(selector) == 0 {
			result = append(result, ss)
			continue
		}

		pods, err := client.ListPods(k8s.DefaultNamespace, selector)
		if err != nil {
			result = append(result, ss)
			continue
		}

		// 并发采集每个 Pod 的网络数据
		podStats := collectPodStats(client, k8s.DefaultNamespace, pods)
		for _, ps := range podStats {
			ss.TotalConnections += ps.Connections
			ss.TotalRxBytes += ps.RxBytes
			ss.TotalTxBytes += ps.TxBytes
		}
		ss.Pods = podStats
		result = append(result, ss)
	}

	c.JSON(http.StatusOK, gin.H{"data": TrafficStatsResponse{
		Services:  result,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}})
}

// collectPodStats 并发采集多个 Pod 的连接数和流量
func collectPodStats(client k8s.K8sAPI, namespace string, pods []corev1.Pod) []PodNetStats {
	stats := make([]PodNetStats, len(pods))
	var wg sync.WaitGroup

	for i, pod := range pods {
		wg.Add(1)
		go func(idx int, p corev1.Pod) {
			defer wg.Done()
			ps := PodNetStats{
				Name:   p.Name,
				Status: string(p.Status.Phase),
			}

			if p.Status.Phase != corev1.PodRunning {
				stats[idx] = ps
				return
			}

			// 读取 /proc/net/tcp + tcp6 获取连接数
			conns, err := getPodConnections(client, namespace, p.Name)
			if err != nil {
				ps.Error = fmt.Sprintf("connections: %v", err)
			} else {
				ps.Connections = conns
			}

			// 读取 /proc/net/dev 获取流量
			rx, tx, err := getPodNetDev(client, namespace, p.Name)
			if err != nil {
				if ps.Error != "" {
					ps.Error += "; "
				}
				ps.Error += fmt.Sprintf("netdev: %v", err)
			} else {
				ps.RxBytes = rx
				ps.TxBytes = tx
			}

			stats[idx] = ps
		}(i, pod)
	}

	wg.Wait()
	return stats
}

// getPodConnections 通过读取 /proc/net/tcp 和 /proc/net/tcp6 统计 ESTABLISHED 连接数
func getPodConnections(client k8s.K8sAPI, namespace, podName string) (int, error) {
	// /proc/net/tcp 格式: 每行第4个字段是状态，01 = ESTABLISHED
	output, err := client.ExecInPod(namespace, podName, []string{"cat", "/proc/net/tcp", "/proc/net/tcp6"})
	if err != nil {
		// tcp6 可能不存在，尝试只读 tcp
		output, err = client.ExecInPod(namespace, podName, []string{"cat", "/proc/net/tcp"})
		if err != nil {
			return 0, err
		}
	}

	count := 0
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		// 跳过表头行（st 字段不是十六进制数字）
		if fields[3] == "01" { // 01 = TCP_ESTABLISHED
			count++
		}
	}
	return count, nil
}

// getPodNetDev 通过读取 /proc/net/dev 获取 rx/tx 字节数
// 排除 lo 接口，累加所有其他接口的流量
func getPodNetDev(client k8s.K8sAPI, namespace, podName string) (rxBytes, txBytes uint64, err error) {
	output, err := client.ExecInPod(namespace, podName, []string{"cat", "/proc/net/dev"})
	if err != nil {
		return 0, 0, err
	}

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// 格式: "eth0: 12345 100 0 0 0 0 0 0 67890 50 0 0 0 0 0 0"
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		iface := strings.TrimSpace(parts[0])
		if iface == "lo" || iface == "Inter-|" || iface == "face" {
			continue
		}

		fields := strings.Fields(parts[1])
		if len(fields) < 10 {
			continue
		}

		rx, e1 := strconv.ParseUint(fields[0], 10, 64)
		tx, e2 := strconv.ParseUint(fields[8], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		rxBytes += rx
		txBytes += tx
	}
	return rxBytes, txBytes, nil
}