package e2bpool_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestPoolRegistersMultiDomainClustersAndRoutesClients(t *testing.T) {
	t.Parallel()

	taskSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sandboxID":"sbx-task","templateID":"tmpl-task"}`))
	}))
	defer taskSrv.Close()

	autoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sandboxID":"sbx-auto","templateID":"tmpl-auto"}`))
	}))
	defer autoSrv.Close()

	pool, err := e2bpool.NewPool(
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-task-cluster",
			Role:            e2bpool.RoleTask,
			DefaultTemplate: "fusion-task-e2b",
			ClientConfig:    e2bclient.Config{APIURL: taskSrv.URL, APIKey: "k-task"},
		},
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-automation-cluster",
			Role:            e2bpool.RoleAutomation,
			DefaultTemplate: "fusion-automation-e2b",
			ClientConfig:    e2bclient.Config{APIURL: autoSrv.URL, APIKey: "k-auto"},
		},
	)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	if !pool.HasCluster("e2b-task-cluster") || !pool.HasCluster("e2b-automation-cluster") || pool.HasCluster("missing") {
		t.Fatalf("unexpected HasCluster results")
	}
	listed := pool.ListClusters()
	if len(listed) != 2 || listed[0].ClusterID != "e2b-automation-cluster" || listed[1].ClusterID != "e2b-task-cluster" {
		t.Fatalf("ListClusters = %#v", listed)
	}

	taskClient, taskCfg, err := pool.Client("e2b-task-cluster")
	if err != nil || taskCfg.DefaultTemplate != "fusion-task-e2b" {
		t.Fatalf("task client err=%v cfg=%#v", err, taskCfg)
	}
	sb, err := taskClient.Create(t.Context(), e2bclient.CreateRequest{TemplateID: taskCfg.DefaultTemplate})
	if err != nil || sb.SandboxID != "sbx-task" {
		t.Fatalf("Create task sandbox = %#v err=%v", sb, err)
	}

	autoClient, autoCfg, err := pool.Client("e2b-automation-cluster")
	if err != nil || autoCfg.Role != e2bpool.RoleAutomation {
		t.Fatalf("auto client err=%v cfg=%#v", err, autoCfg)
	}
	autoSB, err := autoClient.Create(t.Context(), e2bclient.CreateRequest{TemplateID: autoCfg.DefaultTemplate})
	if err != nil || autoSB.SandboxID != "sbx-auto" {
		t.Fatalf("Create auto sandbox = %#v err=%v", autoSB, err)
	}

	if _, _, err := pool.Client("unknown"); !errors.Is(err, e2bpool.ErrClusterNotFound) {
		t.Fatalf("expected ErrClusterNotFound, got %v", err)
	}
}

func TestPoolValidationAndNilReceiverGuards(t *testing.T) {
	t.Parallel()

	var nilPool *e2bpool.Pool
	if nilPool.HasCluster("any") || len(nilPool.ListClusters()) != 0 {
		t.Fatal("nil pool must safely report empty state")
	}
	if _, _, err := nilPool.Client("any"); !errors.Is(err, e2bpool.ErrClusterNotFound) {
		t.Fatalf("expected ErrClusterNotFound on nil pool, got %v", err)
	}
	if _, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: " "}); !errors.Is(err, e2bpool.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty ClusterID, got %v", err)
	}
	if _, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "bad-url", ClientConfig: e2bclient.Config{APIURL: "not-a-url"}}); !errors.Is(err, e2bpool.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid URL, got %v", err)
	}

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-c1",
		ClientConfig: e2bclient.Config{APIURL: "https://api.e2b.local", SandboxDomain: "e2b.local"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pool.RememberSandbox(t.Context(), "e2b-c1", e2bclient.Sandbox{SandboxID: "sbx-1", EnvdAccessToken: "tok-e", TrafficAccessToken: "tok-t"})
	got := pool.ResolveEnvdTarget(t.Context(), "e2b-c1", "sbx-1")
	if got.Domain != "e2b.local" || got.EnvdAccessToken != "tok-e" || got.TrafficAccessToken != "tok-t" {
		t.Fatalf("ResolveEnvdTarget = %#v", got)
	}
	pool.ForgetSandbox(t.Context(), "e2b-c1", "sbx-1")
	after := pool.ResolveEnvdTarget(t.Context(), "e2b-c1", "sbx-1")
	if after.EnvdAccessToken != "" || after.Domain != "e2b.local" {
		t.Fatalf("after ForgetSandbox = %#v", after)
	}
}
