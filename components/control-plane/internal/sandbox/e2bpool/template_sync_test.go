package e2bpool_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestTemplateSyncerStaticSandboxSetAndBuildV2(t *testing.T) {
	t.Parallel()

	var statusChecks atomic.Int32
	v2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates":
			_ = json.NewEncoder(w).Encode(e2bclient.TemplateBuildTicket{TemplateID: "e2b-tpl-99", BuildID: "bld-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates/e2b-tpl-99/builds/bld-1":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/templates/e2b-tpl-99/builds/bld-1/status":
			n := statusChecks.Add(1)
			status := e2bclient.BuildStatusBuilding
			if n >= 2 {
				status = e2bclient.BuildStatusReady
			}
			_ = json.NewEncoder(w).Encode(e2bclient.TemplateBuildInfo{TemplateID: "e2b-tpl-99", BuildID: "bld-1", Status: status})
		default:
			http.NotFound(w, r)
		}
	}))
	defer v2Srv.Close()

	pool, err := e2bpool.NewPool(
		e2bpool.ClusterConfig{
			ClusterID:       "kruise-local",
			DefaultTemplate: "fusion-task-e2b",
			ClientConfig:    e2bclient.Config{APIURL: "https://kruise.invalid", Capabilities: e2bclient.Capabilities{SupportsTemplateBuildV2: false}},
		},
		e2bpool.ClusterConfig{
			ClusterID:    "e2b-cloud",
			ClientConfig: e2bclient.Config{APIURL: v2Srv.URL, Capabilities: e2bclient.Capabilities{SupportsTemplateBuildV2: true}},
		},
	)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	repo := e2bpool.NewMemoryTemplateRepository()
	syncer, err := e2bpool.NewTemplateSyncer(pool, repo)
	if err != nil {
		t.Fatalf("NewTemplateSyncer: %v", err)
	}

	staticRel, err := syncer.SyncTemplate(t.Context(), "kruise-local", "fusion-runtime", "sha256:aaa", e2bclient.TemplateBuildRequest{Alias: "fusion", FromImage: "fusion-runtime@sha256:aaa"})
	if err != nil || staticRel.E2BTemplateID != "fusion-task-e2b" || staticRel.State != e2bpool.TemplateReady {
		t.Fatalf("static SyncTemplate = %#v err=%v", staticRel, err)
	}

	builtRel, err := syncer.SyncTemplate(t.Context(), "e2b-cloud", "fusion-runtime", "sha256:bbb", e2bclient.TemplateBuildRequest{Alias: "fusion-cloud", FromImage: "fusion-runtime@sha256:bbb"})
	if err != nil || builtRel.E2BTemplateID != "e2b-tpl-99" || builtRel.State != e2bpool.TemplateReady {
		t.Fatalf("v2 SyncTemplate = %#v err=%v", builtRel, err)
	}

	idByExact, err := syncer.ResolveReadyTemplate(t.Context(), "e2b-cloud", "fusion-runtime", "sha256:bbb")
	if err != nil || idByExact != "e2b-tpl-99" {
		t.Fatalf("ResolveReadyTemplate exact = %q err=%v", idByExact, err)
	}
	idByKey, err := syncer.ResolveReadyTemplate(t.Context(), "e2b-cloud", "fusion-runtime", "sha256:newer-fallback")
	if err != nil || idByKey != "e2b-tpl-99" {
		t.Fatalf("ResolveReadyTemplate by key = %q err=%v", idByKey, err)
	}
	if _, err := syncer.ResolveReadyTemplate(t.Context(), "e2b-cloud", "missing-key", "sha256:none"); !errors.Is(err, e2bpool.ErrTemplateNotReady) {
		t.Fatalf("expected ErrTemplateNotReady, got %v", err)
	}
}

func TestTemplateSyncerFailureRecordsFailedState(t *testing.T) {
	t.Parallel()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"build error"}`, http.StatusBadRequest)
	}))
	defer failSrv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-fail",
		ClientConfig: e2bclient.Config{APIURL: failSrv.URL, Capabilities: e2bclient.Capabilities{SupportsTemplateBuildV2: true}},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	repo := e2bpool.NewMemoryTemplateRepository()
	syncer, err := e2bpool.NewTemplateSyncer(pool, repo)
	if err != nil {
		t.Fatalf("NewTemplateSyncer: %v", err)
	}

	rel, err := syncer.SyncTemplate(t.Context(), "e2b-fail", "fusion-runtime", "sha256:ccc", e2bclient.TemplateBuildRequest{Alias: "bad", FromImage: "fusion-runtime@sha256:ccc"})
	if err == nil || rel.State != e2bpool.TemplateFailed || rel.LastError == "" {
		t.Fatalf("expected failed release, got rel=%#v err=%v", rel, err)
	}
	stored, ok, getErr := repo.GetRelease(t.Context(), "e2b-fail", "fusion-runtime", "sha256:ccc")
	if getErr != nil || !ok || stored.State != e2bpool.TemplateFailed {
		t.Fatalf("stored release = %#v ok=%v err=%v", stored, ok, getErr)
	}
}

func TestTemplateSyncerHandsOffTimedOutBuildV2ToController(t *testing.T) {
	t.Parallel()

	var ready atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates":
			_ = json.NewEncoder(w).Encode(e2bclient.TemplateBuildTicket{TemplateID: "e2b-tpl-pending", BuildID: "bld-pending"})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates/e2b-tpl-pending/builds/bld-pending":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/templates/e2b-tpl-pending/builds/bld-pending/status":
			status := e2bclient.BuildStatusBuilding
			if ready.Load() {
				status = e2bclient.BuildStatusReady
			} else {
				time.Sleep(20 * time.Millisecond)
			}
			_ = json.NewEncoder(w).Encode(e2bclient.TemplateBuildInfo{TemplateID: "e2b-tpl-pending", BuildID: "bld-pending", Status: status})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-handoff",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, Capabilities: e2bclient.Capabilities{SupportsTemplateBuildV2: true}},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	repo := e2bpool.NewMemoryTemplateRepository()
	syncer, err := e2bpool.NewTemplateSyncer(pool, repo)
	if err != nil {
		t.Fatalf("NewTemplateSyncer: %v", err)
	}
	ctrl, err := e2bpool.NewController(e2bpool.ControllerConfig{
		Pool:   pool,
		Syncer: syncer,
	})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}

	syncCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	rel, err := syncer.SyncTemplate(syncCtx, "e2b-handoff", "runtime-v2", "sha256:pending1", e2bclient.TemplateBuildRequest{
		Alias:     "runtime-v2",
		FromImage: "registry.invalid/runtime@sha256:pending1",
	})
	if err == nil || rel.State != e2bpool.TemplateBuilding || rel.E2BTemplateID != "e2b-tpl-pending" {
		t.Fatalf("expected building handoff on timeout, got rel=%#v err=%v", rel, err)
	}

	ready.Store(true)
	if err := ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	resolved, err := syncer.ResolveReadyTemplate(t.Context(), "e2b-handoff", "runtime-v2", "sha256:pending1")
	if err != nil || resolved != "e2b-tpl-pending" {
		t.Fatalf("expected controller to converge pending build to ready, got %q err=%v", resolved, err)
	}
	if _, err := syncer.ResolveExplicitTemplate(t.Context(), "e2b-handoff", "runtime-v2", "sha256:other-digest"); !errors.Is(err, e2bpool.ErrTemplateNotReady) {
		t.Fatalf("expected ErrTemplateNotReady on mismatched explicit digest, got %v", err)
	}
}
