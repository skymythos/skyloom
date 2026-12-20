package platformtelemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSnapshotUsesLiveNodeMetricsAndPlatformPodAllocations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer token" {
			http.Error(writer, "forbidden", http.StatusForbidden)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/nodes":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"node-a"},"status":{"allocatable":{"cpu":"8","memory":"16Gi","ephemeral-storage":"120Gi","nvidia.com/gpu":"2"},"conditions":[{"type":"Ready","status":"True"}]}}]}`))
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"node-a"},"usage":{"cpu":"530m","memory":"5505Mi"}}]}`))
		case "/api/v1/namespaces/fusion/pods":
			_, _ = writer.Write([]byte(`{"items":[{"spec":{"nodeName":"node-a","containers":[{"resources":{"requests":{"ephemeral-storage":"4Gi"},"limits":{"nvidia.com/gpu":"1"}}}]}}]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	service, err := New(server.URL, "fusion", "token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC) }
	value, err := service.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Nodes) != 1 || !value.Nodes[0].Ready || value.CPUUsageMillis != 530 || value.CPUCapacityMillis != 8000 || value.MemoryUsageBytes != 5505*(1<<20) || value.GPUAllocated != 1 || value.GPUCapacity != 2 || value.StorageRequestedBytes != 4*(1<<30) || value.StorageCapacityBytes != 120*(1<<30) {
		t.Fatalf("Snapshot() = %#v", value)
	}
}

func TestSnapshotFailsClosedWhenMetricsAreUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/nodes" {
			_, _ = writer.Write([]byte(`{"items":[]}`))
			return
		}
		http.Error(writer, "metrics unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	service, err := New(server.URL, "fusion", "token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Snapshot(t.Context()); err == nil {
		t.Fatal("Snapshot() succeeded without live metrics")
	}
}
