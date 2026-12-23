package e2bpool_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestControllerAdvancesPendingBuildsAndReapsOrphanSandboxes(t *testing.T) {
	t.Parallel()

	now := time.Unix(1700000600, 0).UTC()
	var mu sync.Mutex
	var deletedIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/templates/tpl-2/builds/bld-9/status":
			_ = json.NewEncoder(w).Encode(e2bclient.TemplateBuildInfo{
				TemplateID: "tpl-2",
				BuildID:    "bld-9",
				Status:     e2bclient.BuildStatusReady,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{
				{
					SandboxID: "sbx-orphan",
					State:     e2bclient.StateRunning,
					StartedAt: now.Add(-10 * time.Minute),
					Metadata: map[string]string{
						"fusion.installation_id": "inst-a",
						"fusion.workspace_id":    "ws-1",
						"fusion.run_id":          "run-dead",
					},
				},
				{
					SandboxID: "sbx-too-young",
					State:     e2bclient.StateRunning,
					StartedAt: now.Add(-1 * time.Minute),
					Metadata: map[string]string{
						"fusion.installation_id": "inst-a",
						"fusion.workspace_id":    "ws-1",
						"fusion.run_id":          "run-dead",
					},
				},
				{
					SandboxID: "sbx-active",
					State:     e2bclient.StateRunning,
					StartedAt: now.Add(-20 * time.Minute),
					Metadata: map[string]string{
						"fusion.installation_id": "inst-a",
						"fusion.workspace_id":    "ws-1",
						"fusion.run_id":          "run-live",
					},
				},
				{
					SandboxID: "sbx-other-install",
					State:     e2bclient.StateRunning,
					StartedAt: now.Add(-20 * time.Minute),
					Metadata: map[string]string{
						"fusion.installation_id": "inst-other",
						"fusion.workspace_id":    "ws-1",
						"fusion.run_id":          "run-dead",
					},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-orphan":
			mu.Lock()
			deletedIDs = append(deletedIDs, "sbx-orphan")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-c1",
		DefaultTemplate: "tpl-default",
		ClientConfig:    e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local"},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	repo := e2bpool.NewMemoryTemplateRepository()
	syncer, err := e2bpool.NewTemplateSyncer(pool, repo)
	if err != nil {
		t.Fatalf("NewTemplateSyncer: %v", err)
	}
	syncer.RegisterPendingBuild("e2b-c1", "runtime-x", "sha256:abc", e2bclient.TemplateBuildTicket{
		TemplateID: "tpl-2",
		BuildID:    "bld-9",
	})

	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool:           pool,
		Syncer:         syncer,
		InstallationID: "inst-a",
		Interval:       time.Hour,
		OrphanMinAge:   5 * time.Minute,
		Now:            func() time.Time { return now },
		IsRunActive: func(_ context.Context, _, runID string) (bool, error) {
			return runID == "run-live", nil
		},
	})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}

	resolved, err := syncer.ResolveReadyTemplate(t.Context(), "e2b-c1", "runtime-x", "sha256:abc")
	if err != nil || resolved != "tpl-2" {
		t.Fatalf("expected pending build resolved to tpl-2, got %q err=%v", resolved, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deletedIDs) != 1 || deletedIDs[0] != "sbx-orphan" {
		t.Fatalf("expected only sbx-orphan deleted, got %v", deletedIDs)
	}
}

func TestControllerSyncsDynamicClustersAndCatalogImages(t *testing.T) {
	t.Parallel()

	dynSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer dynSrv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "static-c", DefaultTemplate: "static-tpl",
		ClientConfig: e2bclient.Config{APIURL: dynSrv.URL, SandboxDomain: "e2b.local"},
	})
	repo := e2bpool.NewMemoryTemplateRepository()
	syncer, _ := e2bpool.NewTemplateSyncer(pool, repo)

	includeDyn := true
	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool:   pool,
		Syncer: syncer,
		Clusters: func(context.Context) ([]e2bpool.ClusterConfig, error) {
			if !includeDyn {
				return nil, nil
			}
			return []e2bpool.ClusterConfig{{
				ClusterID: "dyn-c", DefaultTemplate: "dyn-tpl",
				ClientConfig: e2bclient.Config{APIURL: dynSrv.URL, SandboxDomain: "e2b.local"},
			}}, nil
		},
		Images: func(context.Context) ([]e2bpool.CatalogImageSpec, error) {
			return []e2bpool.CatalogImageSpec{{
				ClusterID:          "dyn-c",
				LogicalTemplateKey: "runtime-a",
				ImageRef:           "registry.invalid/fusion/runner@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				ImageDigest:        "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #1: %v", err)
	}
	if !pool.HasCluster("dyn-c") || !pool.HasCluster("static-c") {
		t.Fatalf("expected dyn-c and static-c registered: %+v", pool.ListClusters())
	}
	resolved, err := syncer.ResolveReadyTemplate(t.Context(), "dyn-c", "runtime-a", "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil || resolved != "dyn-tpl" {
		t.Fatalf("expected catalog image synced to dyn-tpl, got %q err=%v", resolved, err)
	}

	includeDyn = false
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #2: %v", err)
	}
	if pool.HasCluster("dyn-c") || !pool.HasCluster("static-c") {
		t.Fatalf("expected dyn-c unregistered while preserving static-c: %+v", pool.ListClusters())
	}
}

func TestPoolRememberSandboxPreservesStoredTokens(t *testing.T) {
	t.Parallel()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: "https://e2b.invalid", SandboxDomain: "e2b.local"},
	})
	pool.RememberSandbox(t.Context(), "c1", e2bclient.Sandbox{
		SandboxID: "sbx-1", EnvdAccessToken: "envd-tok-1", TrafficAccessToken: "traf-tok-1", Domain: "custom.domain",
	})
	pool.RememberSandbox(t.Context(), "c1", e2bclient.Sandbox{
		SandboxID: "sbx-1",
	})
	target := pool.ResolveEnvdTarget(t.Context(), "c1", "sbx-1")
	if target.EnvdAccessToken != "envd-tok-1" || target.TrafficAccessToken != "traf-tok-1" || target.Domain != "custom.domain" {
		t.Fatalf("expected preserved envd token and domain, got %+v", target)
	}
}

func TestControllerZeroStartedAtGraceWindow(t *testing.T) {
	t.Parallel()

	fakeNow := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	var deleted atomic.Int32
	var listItems atomic.Bool
	listItems.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			if !listItems.Load() {
				_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
				return
			}
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{{
				SandboxID: "sbx-zero",
				State:     e2bclient.StateRunning,
				Metadata: map[string]string{
					"fusion.installation_id": "inst-z",
					"fusion.workspace_id":    "ws-z",
					"fusion.run_id":          "run-z",
				},
			}})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-zero":
			deleted.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool:           pool,
		InstallationID: "inst-z",
		OrphanMinAge:   5 * time.Minute,
		Now:            func() time.Time { return fakeNow },
		IsRunActive:    func(context.Context, string, string) (bool, error) { return false, nil },
	})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #1: %v", err)
	}
	if deleted.Load() != 0 {
		t.Fatalf("expected zero-StartedAt sandbox spared on first sight, deleted=%d", deleted.Load())
	}
	fakeNow = fakeNow.Add(6 * time.Minute)
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #2: %v", err)
	}
	if deleted.Load() != 1 {
		t.Fatalf("expected zero-StartedAt sandbox deleted after grace period, got %d", deleted.Load())
	}
	listItems.Store(false)
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #3 (prune vanished): %v", err)
	}
}

func TestControllerNotifiesOnDynamicClusterFieldAndMembershipChanges(t *testing.T) {
	t.Parallel()

	dynSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer dynSrv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "static-c", DefaultTemplate: "static-tpl",
		ClientConfig: e2bclient.Config{APIURL: dynSrv.URL, SandboxDomain: "e2b.local"},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	var mu sync.Mutex
	desired := []e2bpool.ClusterConfig{{
		ClusterID: "dyn-1", DefaultTemplate: "tpl-a",
		ClientConfig: e2bclient.Config{
			APIURL: dynSrv.URL, APIKey: "tok-1", SandboxDomain: "dyn.local",
			DataProxyAddr: "gw-a.local:7788", DataScheme: "http",
			Capabilities: e2bclient.Capabilities{SupportsPauseResume: false, IsolationRuntime: "runc"},
		},
	}}
	var notifications [][]string
	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool: pool,
		Clusters: func(context.Context) ([]e2bpool.ClusterConfig, error) {
			mu.Lock()
			defer mu.Unlock()
			out := make([]e2bpool.ClusterConfig, len(desired))
			copy(out, desired)
			return out, nil
		},
		OnClustersChanged: func(_ context.Context, ids []string) {
			mu.Lock()
			notifications = append(notifications, append([]string(nil), ids...))
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}

	// Pass 1: dynamic cluster added.
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #1: %v", err)
	}
	// Pass 2: unchanged -> callback must not fire again.
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #2: %v", err)
	}
	// Pass 3: update DataProxyAddr / Capabilities / SandboxDomain -> must re-register and notify.
	mu.Lock()
	desired[0].ClientConfig.DataProxyAddr = "gw-b.local:7788"
	desired[0].ClientConfig.SandboxDomain = "dyn-next.local"
	desired[0].ClientConfig.Capabilities.SupportsPauseResume = true
	desired[0].ClientConfig.Capabilities.IsolationRuntime = "kata"
	mu.Unlock()
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #3: %v", err)
	}
	_, updatedCfg, err := pool.Client("dyn-1")
	if err != nil || updatedCfg.ClientConfig.DataProxyAddr != "gw-b.local:7788" ||
		updatedCfg.ClientConfig.SandboxDomain != "dyn-next.local" ||
		!updatedCfg.ClientConfig.Capabilities.SupportsPauseResume ||
		updatedCfg.ClientConfig.Capabilities.IsolationRuntime != "kata" {
		t.Fatalf("updated dynamic cluster cfg = %+v, err=%v", updatedCfg, err)
	}
	// Pass 4: remove dynamic cluster -> callback fires with only static-c.
	mu.Lock()
	desired = nil
	mu.Unlock()
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce #4: %v", err)
	}
	if pool.HasCluster("dyn-1") {
		t.Fatal("expected dyn-1 removed from pool")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(notifications) != 3 {
		t.Fatalf("expected 3 change notifications (add, update, remove), got %d: %#v", len(notifications), notifications)
	}
	if len(notifications[0]) != 2 || notifications[0][0] != "dyn-1" || notifications[0][1] != "static-c" ||
		len(notifications[2]) != 1 || notifications[2][0] != "static-c" {
		t.Fatalf("unexpected notification snapshots = %#v", notifications)
	}
}

func TestControllerReconcileWaitHonorsContext(t *testing.T) {
	t.Parallel()

	client := e2bclient.Config{APIURL: "http://127.0.0.1:8000", SandboxDomain: "e2b.local"}
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "static", DefaultTemplate: "initial", ClientConfig: client})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	resume := make(chan struct{})
	first := make(chan error, 1)
	var reads atomic.Int32
	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool: pool,
		Clusters: func(context.Context) ([]e2bpool.ClusterConfig, error) {
			if reads.Add(1) == 1 {
				close(entered)
				<-resume
				return nil, nil
			}
			return []e2bpool.ClusterConfig{{ClusterID: "dynamic", DefaultTemplate: "new", ClientConfig: client}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { first <- ctrl.ReconcileOnce(t.Context()) }()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	waitErr := ctrl.ReconcileOnce(ctx)
	close(resume)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(waitErr, context.DeadlineExceeded) || reads.Load() != 1 {
		t.Fatalf("second pass overlapped the first: err=%v reads=%d", waitErr, reads.Load())
	}
	if err := ctrl.ReconcileOnce(t.Context()); err != nil || !pool.HasCluster("dynamic") {
		t.Fatalf("dynamic cluster not mounted after the first pass: %v", err)
	}
}
