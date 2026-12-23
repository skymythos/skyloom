package platformtelemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const serviceAccountPath = "/var/run/secrets/kubernetes.io/serviceaccount"

type Node struct {
	Name                  string `json:"name"`
	Ready                 bool   `json:"ready"`
	CPUUsageMillis        int64  `json:"cpuUsageMillis"`
	CPUCapacityMillis     int64  `json:"cpuCapacityMillis"`
	MemoryUsageBytes      int64  `json:"memoryUsageBytes"`
	MemoryCapacityBytes   int64  `json:"memoryCapacityBytes"`
	GPUAllocated          int64  `json:"gpuAllocated"`
	GPUCapacity           int64  `json:"gpuCapacity"`
	StorageRequestedBytes int64  `json:"storageRequestedBytes"`
	StorageCapacityBytes  int64  `json:"storageCapacityBytes"`
}

type Snapshot struct {
	Nodes                 []Node    `json:"nodes"`
	CPUUsageMillis        int64     `json:"cpuUsageMillis"`
	CPUCapacityMillis     int64     `json:"cpuCapacityMillis"`
	MemoryUsageBytes      int64     `json:"memoryUsageBytes"`
	MemoryCapacityBytes   int64     `json:"memoryCapacityBytes"`
	GPUAllocated          int64     `json:"gpuAllocated"`
	GPUCapacity           int64     `json:"gpuCapacity"`
	StorageRequestedBytes int64     `json:"storageRequestedBytes"`
	StorageCapacityBytes  int64     `json:"storageCapacityBytes"`
	CollectedAt           time.Time `json:"collectedAt"`
}

type Service struct {
	baseURL   string
	namespace string
	token     string
	client    *http.Client
	now       func() time.Time
}

func New(baseURL, namespace, token string, client *http.Client) (*Service, error) {
	baseURL, namespace, token = strings.TrimRight(strings.TrimSpace(baseURL), "/"), strings.TrimSpace(namespace), strings.TrimSpace(token)
	if baseURL == "" || namespace == "" || token == "" || client == nil {
		return nil, errors.New("Kubernetes telemetry configuration is incomplete")
	}
	return &Service{baseURL: baseURL, namespace: namespace, token: token, client: client, now: time.Now}, nil
}

func NewInCluster() (*Service, error) {
	host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
	port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS"))
	if port == "" {
		port = "443"
	}
	if host == "" {
		return nil, errors.New("KUBERNETES_SERVICE_HOST is unavailable")
	}
	token, err := os.ReadFile(serviceAccountPath + "/token")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account token: %w", err)
	}
	certificate, err := os.ReadFile(serviceAccountPath + "/ca.crt")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account CA: %w", err)
	}
	namespace, err := os.ReadFile(serviceAccountPath + "/namespace")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account namespace: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		return nil, errors.New("Kubernetes service-account CA is invalid")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return New("https://"+host+":"+port, string(namespace), string(token), safehttp.NewWithTransport(transport, 10*time.Second, false))
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	var nodes nodeList
	if err := s.get(ctx, "/api/v1/nodes", &nodes); err != nil {
		return Snapshot{}, fmt.Errorf("list Kubernetes nodes: %w", err)
	}
	var metrics nodeMetricsList
	if err := s.get(ctx, "/apis/metrics.k8s.io/v1beta1/nodes", &metrics); err != nil {
		return Snapshot{}, fmt.Errorf("read Kubernetes node metrics: %w", err)
	}
	var pods podList
	if err := s.get(ctx, "/api/v1/namespaces/"+s.namespace+"/pods", &pods); err != nil {
		return Snapshot{}, fmt.Errorf("list platform pods: %w", err)
	}
	metricByNode := make(map[string]map[string]string, len(metrics.Items))
	for _, metric := range metrics.Items {
		metricByNode[metric.Metadata.Name] = metric.Usage
	}
	allocatedByNode := map[string]struct{ gpu, storage int64 }{}
	for _, pod := range pods.Items {
		row := allocatedByNode[pod.Spec.NodeName]
		for _, container := range pod.Spec.Containers {
			row.gpu += quantityInteger(container.Resources.Limits["nvidia.com/gpu"])
			row.storage += quantityBytes(container.Resources.Requests["ephemeral-storage"])
		}
		allocatedByNode[pod.Spec.NodeName] = row
	}
	result := Snapshot{Nodes: make([]Node, 0, len(nodes.Items)), CollectedAt: s.now().UTC()}
	for _, value := range nodes.Items {
		metric := metricByNode[value.Metadata.Name]
		allocated := allocatedByNode[value.Metadata.Name]
		node := Node{Name: value.Metadata.Name, Ready: nodeReady(value.Status.Conditions), CPUUsageMillis: quantityCPUMillis(metric["cpu"]), CPUCapacityMillis: quantityCPUMillis(value.Status.Allocatable["cpu"]), MemoryUsageBytes: quantityBytes(metric["memory"]), MemoryCapacityBytes: quantityBytes(value.Status.Allocatable["memory"]), GPUAllocated: allocated.gpu, GPUCapacity: quantityInteger(value.Status.Allocatable["nvidia.com/gpu"]), StorageRequestedBytes: allocated.storage, StorageCapacityBytes: quantityBytes(value.Status.Allocatable["ephemeral-storage"])}
		result.Nodes = append(result.Nodes, node)
		result.CPUUsageMillis += node.CPUUsageMillis
		result.CPUCapacityMillis += node.CPUCapacityMillis
		result.MemoryUsageBytes += node.MemoryUsageBytes
		result.MemoryCapacityBytes += node.MemoryCapacityBytes
		result.GPUAllocated += node.GPUAllocated
		result.GPUCapacity += node.GPUCapacity
		result.StorageRequestedBytes += node.StorageRequestedBytes
		result.StorageCapacityBytes += node.StorageCapacityBytes
	}
	return result, nil
}

func (s *Service) get(ctx context.Context, path string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+s.token)
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(target)
}

type metadata struct {
	Name string `json:"name"`
}
type nodeCondition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}
type nodeList struct {
	Items []struct {
		Metadata metadata `json:"metadata"`
		Status   struct {
			Allocatable map[string]string `json:"allocatable"`
			Conditions  []nodeCondition   `json:"conditions"`
		} `json:"status"`
	} `json:"items"`
}
type nodeMetricsList struct {
	Items []struct {
		Metadata metadata          `json:"metadata"`
		Usage    map[string]string `json:"usage"`
	} `json:"items"`
}
type podList struct {
	Items []struct {
		Spec struct {
			NodeName   string `json:"nodeName"`
			Containers []struct {
				Resources struct{ Requests, Limits map[string]string } `json:"resources"`
			} `json:"containers"`
		} `json:"spec"`
	} `json:"items"`
}

func nodeReady(conditions []nodeCondition) bool {
	for _, value := range conditions {
		if value.Type == "Ready" {
			return value.Status == "True"
		}
	}
	return false
}
func quantityInteger(value string) int64 {
	result, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return result
}
func quantityCPUMillis(value string) int64 {
	value = strings.TrimSpace(value)
	if strings.HasSuffix(value, "n") {
		raw, _ := strconv.ParseInt(strings.TrimSuffix(value, "n"), 10, 64)
		return raw / 1_000_000
	}
	if strings.HasSuffix(value, "u") {
		raw, _ := strconv.ParseInt(strings.TrimSuffix(value, "u"), 10, 64)
		return raw / 1_000
	}
	if strings.HasSuffix(value, "m") {
		raw, _ := strconv.ParseInt(strings.TrimSuffix(value, "m"), 10, 64)
		return raw
	}
	raw, _ := strconv.ParseFloat(value, 64)
	return int64(raw * 1000)
}
func quantityBytes(value string) int64 {
	value = strings.TrimSpace(value)
	units := []struct {
		suffix     string
		multiplier float64
	}{{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}}
	for _, unit := range units {
		if strings.HasSuffix(value, unit.suffix) {
			raw, _ := strconv.ParseFloat(strings.TrimSuffix(value, unit.suffix), 64)
			return int64(raw * unit.multiplier)
		}
	}
	raw, _ := strconv.ParseFloat(value, 64)
	return int64(raw)
}
