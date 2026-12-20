package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestLoadManagedE2BConfigAndS3Normalization(t *testing.T) {
	t.Parallel()
	if _, err := loadManagedE2BConfig(func(string) (string, bool) { return "", false }); err == nil {
		t.Fatal("expected error when FUSION_MANAGED_E2B_API_URL is missing")
	}
	if _, err := loadManagedE2BConfig(func(k string) (string, bool) {
		if k == "FUSION_MANAGED_E2B_ENABLED" {
			return "false", true
		}
		return "", false
	}); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("expected retired error when FUSION_MANAGED_E2B_ENABLED=false, got %v", err)
	}

	keyPath := filepath.Join(t.TempDir(), "e2b-key")
	if err := os.WriteFile(keyPath, []byte("secret-e2b-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envMap := map[string]string{
		"FUSION_MANAGED_E2B_API_KEY_FILE": keyPath,
	}
	if _, err := loadManagedE2BConfig(func(k string) (string, bool) { v, ok := envMap[k]; return v, ok }); err == nil {
		t.Fatal("expected error when FUSION_MANAGED_E2B_API_URL is missing")
	}

	envMap["FUSION_MANAGED_E2B_API_URL"] = "http://sandbox-manager.sandbox-system.svc:7788"
	envMap["FUSION_MANAGED_E2B_DATA_PROXY_ADDR"] = "sandbox-manager.sandbox-system.svc:7788"
	envMap["FUSION_CAPABILITY_S3_ENDPOINT"] = "fusion-ministack.svc:4566"
	envMap["FUSION_CAPABILITY_S3_SECURE"] = "0"
	envMap["FUSION_CAPABILITY_S3_BUCKET"] = "fusion-cap"
	envMap["FUSION_CAPABILITY_S3_ACCESS_KEY"] = "ak"
	envMap["FUSION_CAPABILITY_S3_SECRET_KEY"] = "sk"

	cfg, err := loadManagedE2BConfig(func(k string) (string, bool) { v, ok := envMap[k]; return v, ok })
	if err != nil {
		t.Fatalf("loadManagedE2BConfig: %v", err)
	}
	if len(cfg.clusters) != 2 || cfg.clusters[0].ClientConfig.APIKey != "secret-e2b-token" {
		t.Fatalf("loaded clusters = %+v", cfg.clusters)
	}
	if cfg.s3.Endpoint != "http://fusion-ministack.svc:4566" || cfg.s3.Prefix != defaultTranscriptPrefix || !cfg.s3.UsePathStyle {
		t.Fatalf("normalized S3 = %+v", cfg.s3)
	}
	if cfg.transcriptRetentionDays != 30 {
		t.Fatalf("default retention = %d, want 30", cfg.transcriptRetentionDays)
	}
	envMap["FUSION_MANAGED_TRANSCRIPT_RETENTION_DAYS"] = "0"
	cfg, err = loadManagedE2BConfig(func(k string) (string, bool) { v, ok := envMap[k]; return v, ok })
	if err != nil || cfg.transcriptRetentionDays != 0 {
		t.Fatalf("zero retention = %+v err=%v", cfg.transcriptRetentionDays, err)
	}
	envMap["FUSION_CAPABILITY_S3_ENDPOINT"] = "oss-cn-beijing-internal.aliyuncs.com"
	envMap["FUSION_CAPABILITY_S3_SECURE"] = "1"
	cfg, err = loadManagedE2BConfig(func(k string) (string, bool) { v, ok := envMap[k]; return v, ok })
	if err != nil {
		t.Fatalf("loadManagedE2BConfig OSS: %v", err)
	}
	if cfg.s3.Endpoint != "https://oss-cn-beijing-internal.aliyuncs.com" || cfg.s3.UsePathStyle {
		t.Fatalf("OSS S3 config = %+v, want https virtual-hosted", cfg.s3)
	}
}

func TestOpenManagedE2BRuntimeWiresTaskAndCowork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-live-1", TemplateID: "fusion-task-e2b"})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-live-1":
			_ = json.NewEncoder(w).Encode(e2bclient.SandboxInfo{SandboxID: "sbx-live-1", State: e2bclient.StateRunning})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	keyFile := filepath.Join(t.TempDir(), "api-key")
	if err := os.WriteFile(keyFile, []byte("e2b-local-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MANAGED_E2B_ENABLED", "true")
	t.Setenv("FUSION_MANAGED_E2B_API_URL", srv.URL)
	t.Setenv("FUSION_MANAGED_E2B_API_KEY_FILE", keyFile)
	t.Setenv("FUSION_MANAGED_E2B_DATA_PROXY_ADDR", strings.TrimPrefix(srv.URL, "http://"))
	t.Setenv("FUSION_MANAGED_TRANSCRIPT_S3_MEMORY", "true")

	life := newLifecycle()
	defer life.Close()

	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.taskProviderMode = e2bProviderID
	rt, err := openManagedE2BRuntime(life, in)
	if err != nil {
		t.Fatalf("openManagedE2BRuntime: %v", err)
	}
	in.managedE2B = rt

	var devCalls int
	sandboxes, err := openExecutionSandboxes(life, in, nil, countingAgentSandbox(&devCalls, nil))
	if err != nil {
		t.Fatalf("openExecutionSandboxes: %v", err)
	}
	if devCalls != 1 {
		t.Fatalf("development adapter calls = %d, want 1", devCalls)
	}
	if sandboxes.taskMountedID != defaultE2BTaskClusterID || sandboxes.agentsMountedID != defaultE2BAgentsClusterID {
		t.Fatalf("mounted clusters = %+v", sandboxes)
	}
	if !sandboxes.extraTaskClusterMounted(defaultE2BAgentsClusterID) {
		t.Fatal("extraTaskClusterMounted did not accept E2B agents cluster")
	}

	sel, err := sandboxes.resolveSandbox(t.Context(), sandboxcatalog.MatchRequest{
		WorkspaceID: "ws-e2b",
		Platform:    "linux/" + goruntime.GOARCH,
		InstanceID:  defaultE2BTaskClusterID,
	}, remotetask.RuntimeSelection{RunnerImage: executionTestRunnerImage})
	if err != nil || sel.ProviderID != e2bProviderID || sel.InstanceID != defaultE2BTaskClusterID {
		t.Fatalf("resolveSandbox = %+v err=%v", sel, err)
	}

	dialer := rt.dialRunnerAccess(in)
	access := sandboxruntime.RunnerAccess{
		Mode:       sandboxruntime.RunnerAccessDirect,
		Endpoint:   managedrunner.FormatEndpoint(defaultE2BTaskClusterID, "sbx-live-1"),
		Generation: 1,
	}
	if !usesManagedE2BRunner(sandboxruntime.Handle{ProviderID: e2bProviderID}, access) {
		t.Fatal("E2B runner endpoint would be routed through the network relay")
	}
	client, err := dialer(access, "ignored-token")
	if err != nil {
		t.Fatalf("dialRunnerAccess(e2b): %v", err)
	}
	defer func() { _ = client.Close() }()
	if err := client.Health(t.Context()); err != nil {
		t.Fatalf("dialed E2B client Health: %v", err)
	}

	coworkSvc := &agentsservice.Service{}
	if err := appcowork.ConfigureSandboxes(coworkSvc, rt.worker); err != nil {
		t.Fatalf("ConfigureSandboxes: %v", err)
	}
	if coworkSvc.Workers != rt.worker {
		t.Fatal("expected coworkSvc.Workers to be wired to managedworker.Worker")
	}
	if rt.managedMCP == nil {
		t.Fatal("expected rt.managedMCP bridge handler to be initialized")
	}
	mux := http.NewServeMux()
	registerInternalRoutes(mux, newInternalRoutes(&execution{
		e2bPreview: rt.previewProxy, managedLLM: rt.managedLLM, managedLive: rt.managedLive, managedMCP: rt.managedMCP,
	}))
	mcpReq := httptest.NewRequest(http.MethodPost, "/internal/managed-mcp/unknown-lease", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	mcpRec := httptest.NewRecorder()
	mux.ServeHTTP(mcpRec, mcpReq)
	if mcpRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected /internal/managed-mcp/ registered and returning 401 on unknown lease, got %d", mcpRec.Code)
	}
	liveUnauth := httptest.NewRequest(http.MethodPost, "/internal/managed-live?workspace_id=ws&run_id=r1", nil)
	liveRec := httptest.NewRecorder()
	mux.ServeHTTP(liveRec, liveUnauth)
	if liveRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected POST /internal/managed-live returning 401 without bearer, got %d", liveRec.Code)
	}
	liveAuth := httptest.NewRequest(http.MethodPost, "/internal/managed-live?workspace_id=ws&run_id=r1", nil)
	liveAuth.Header.Set("Authorization", "Bearer "+rt.livePeerToken)
	liveAuthRec := httptest.NewRecorder()
	mux.ServeHTTP(liveAuthRec, liveAuth)
	if liveAuthRec.Code != http.StatusNoContent {
		t.Fatalf("expected authenticated POST /internal/managed-live returning 204, got %d", liveAuthRec.Code)
	}
	if err := rt.ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ctrl.ReconcileOnce: %v", err)
	}
	if _, rErr := rt.syncer.ResolveReadyTemplate(t.Context(), defaultE2BTaskClusterID, "workflow-default", ""); rErr != nil {
		t.Fatalf("expected workflow-default synced onto task cluster: %v", rErr)
	}
	if err := rt.onChildTaskTerminal(t.Context(), remotetask.TaskTerminalNotification{TaskID: "child-missing", Status: remotetask.TaskCompleted}); err != nil {
		t.Fatalf("onChildTaskTerminal missing task err = %v", err)
	}
}

func TestManagedE2BRunnerDoesNotBypassUnrelatedRelayAccess(t *testing.T) {
	for _, tc := range []struct {
		provider string
		mode     sandboxruntime.RunnerAccessMode
		endpoint string
	}{
		{"agent-sandbox", sandboxruntime.RunnerAccessDirect, managedrunner.FormatEndpoint("cluster", "sandbox")},
		{e2bProviderID, sandboxruntime.RunnerAccessRelay, managedrunner.FormatEndpoint("cluster", "sandbox")},
		{e2bProviderID, sandboxruntime.RunnerAccessDirect, "http://10.244.0.21:8081"},
	} {
		if usesManagedE2BRunner(sandboxruntime.Handle{ProviderID: tc.provider}, sandboxruntime.RunnerAccess{Mode: tc.mode, Endpoint: tc.endpoint}) {
			t.Fatalf("unexpected in-process runner for %v", tc)
		}
	}
}

type expiredRetainStore struct {
	managed.Store
	expiredRunID string
}

func (s expiredRetainStore) GetRun(ctx context.Context, workspaceID, runID string) (managed.RunRecord, error) {
	rec, err := s.Store.GetRun(ctx, workspaceID, runID)
	if err == nil && runID == s.expiredRunID {
		rec.UpdatedAt = time.Now().UTC().Add(-40 * time.Minute)
	}
	return rec, err
}

func TestManagedE2BRunActiveChecker(t *testing.T) {
	t.Parallel()

	mem := managed.NewMemoryStore()
	mustCreate := func(runID string, retain bool, terminal bool) {
		t.Helper()
		_, _, err := mem.CreateOrGetRun(t.Context(), managed.RunSpec{
			WorkspaceID:         "ws-chk",
			RunID:               runID,
			Domain:              managed.DomainTask,
			ClusterID:           "c1",
			RetainSandboxOnExit: retain,
			Nodes:               []managed.NodeSpec{{ID: "n1"}},
		})
		if err != nil {
			t.Fatalf("CreateRun(%s): %v", runID, err)
		}
		if !terminal {
			return
		}
		rec, ok, err := mem.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
		if err != nil || !ok || rec.RunID != runID {
			t.Fatalf("ClaimNextRun(%s) ok=%v rec=%+v err=%v", runID, ok, rec, err)
		}
		if err := mem.CompleteRun(t.Context(), "ws-chk", runID, rec.WriterEpoch, managed.RunResult{}); err != nil {
			t.Fatalf("CompleteRun(%s): %v", runID, err)
		}
	}

	mustCreate("run-done-no-retain", false, true)
	mustCreate("run-done-retain-fresh", true, true)
	mustCreate("run-done-retain-expired", true, true)
	mustCreate("run-queued", false, false)

	rt := &managedE2BRuntime{store: expiredRetainStore{Store: mem, expiredRunID: "run-done-retain-expired"}}
	checker := rt.runActiveChecker()

	cases := []struct {
		runID string
		want  bool
	}{
		{runID: "run-queued", want: true},
		{runID: "run-done-retain-fresh", want: true},
		{runID: "run-done-no-retain", want: false},
		{runID: "run-done-retain-expired", want: false},
		{runID: "run-missing", want: false},
	}
	for _, tc := range cases {
		got, err := checker(t.Context(), "ws-chk", tc.runID)
		if err != nil || got != tc.want {
			t.Fatalf("checker(%s) = (%v, %v), want (%v, nil)", tc.runID, got, err, tc.want)
		}
	}
}

func TestManagedE2BDynamicClusterTaskAndAutomationRouting(t *testing.T) {
	staticSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer staticSrv.Close()

	dynSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer dynSrv.Close()

	keyFile := filepath.Join(t.TempDir(), "api-key")
	if err := os.WriteFile(keyFile, []byte("e2b-static-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MANAGED_E2B_ENABLED", "true")
	t.Setenv("FUSION_MANAGED_E2B_API_URL", staticSrv.URL)
	t.Setenv("FUSION_MANAGED_E2B_API_KEY_FILE", keyFile)
	t.Setenv("FUSION_MANAGED_E2B_DATA_PROXY_ADDR", strings.TrimPrefix(staticSrv.URL, "http://"))
	t.Setenv("FUSION_MANAGED_TRANSCRIPT_S3_MEMORY", "true")

	life := newLifecycle()
	defer life.Close()

	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.taskProviderMode = e2bProviderID
	in.developmentProviderMode = "agent-sandbox"
	if err := in.sandboxCatalogService.SetTokenKey([]byte(executionTestTokenKey)); err != nil {
		t.Fatal(err)
	}
	if err := in.sandboxRuntimeService.SetRuntimeClusters(runtimeClusterSource{catalog: in.sandboxCatalogService}); err != nil {
		t.Fatal(err)
	}
	rt, err := openManagedE2BRuntime(life, in)
	if err != nil {
		t.Fatalf("openManagedE2BRuntime: %v", err)
	}
	in.managedE2B = rt

	var devCalls int
	sandboxes, err := openExecutionSandboxes(life, in, nil, countingAgentSandbox(&devCalls, nil))
	if err != nil {
		t.Fatalf("openExecutionSandboxes: %v", err)
	}
	resolvers := taskRuntimeResolvers{
		runtimes:                in.sandboxRuntimeService,
		taskMountedID:           sandboxes.taskMountedID,
		extraTaskClusterMounted: sandboxes.extraTaskClusterMounted,
	}

	// Static e2b-task-pool passes resolveTaskRuntime (including RequireRunnableTaskCluster without secret-lease)
	// and is rejected for SkyBot development.
	staticTaskSel, err := resolvers.resolveTaskRuntime(t.Context(), remotetask.CreateRequest{WorkspaceID: "ws-e2b-1"})
	if err != nil || staticTaskSel.ProviderInstanceID != defaultE2BTaskClusterID {
		t.Fatalf("static resolveTaskRuntime = %+v err=%v", staticTaskSel, err)
	}
	if err := in.sandboxRuntimeService.RequireRunnableDevelopmentCluster(t.Context(), defaultE2BTaskClusterID); err == nil {
		t.Fatal("expected RequireRunnableDevelopmentCluster to reject e2b-task-pool")
	}

	// Dynamically register an external E2B gateway cluster (http://, no secret-lease, full E2BConfig).
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	e2bFeatures := []sandboxcatalog.Feature{{Name: "bootstrap", Version: 1}, {Name: "lifecycle", Version: 1}, {Name: "runner-access", Version: 1}}
	dynInstance, err := in.sandboxCatalogService.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{
		Instance: sandboxcatalog.ProviderInstance{
			ID: "e2b-cube", Name: "Cube E2B Gateway", ProviderID: e2bProviderID,
			Endpoint:          dynSrv.URL,
			ProtocolVersions:  []string{sandboxcatalog.ProtocolVersion},
			Features:          e2bFeatures,
			ArtifactKinds:     []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage},
			Platforms:         []string{"linux/" + goruntime.GOARCH},
			RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect},
			State:             sandboxcatalog.InstanceEnabled,
			Capacity:          sandboxcatalog.CapacityAvailable,
			E2BConfig: &sandboxcatalog.E2BClusterConfig{
				SandboxDomain:       "cube.local",
				DataProxyAddr:       strings.TrimPrefix(dynSrv.URL, "http://"),
				DataScheme:          "http",
				DefaultTemplate:     "cube-tpl",
				SupportsPauseResume: true,
				IsolationRuntime:    "kata",
			},
		},
		ConnectionToken: "dyn-e2b-secret",
	})
	if err != nil {
		t.Fatalf("SaveInstance(e2b-cube): %v", err)
	}

	if err := rt.ctrl.ReconcileOnce(t.Context()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	_, dynCfg, err := rt.pool.Client("e2b-cube")
	if err != nil || dynCfg.ClientConfig.APIKey != "dyn-e2b-secret" ||
		dynCfg.ClientConfig.SandboxDomain != "cube.local" ||
		dynCfg.ClientConfig.DataProxyAddr != strings.TrimPrefix(dynSrv.URL, "http://") ||
		dynCfg.ClientConfig.DataScheme != "http" ||
		dynCfg.DefaultTemplate != "cube-tpl" ||
		!dynCfg.ClientConfig.Capabilities.SupportsPauseResume ||
		dynCfg.ClientConfig.Capabilities.IsolationRuntime != "kata" {
		t.Fatalf("hot-registered dynamic E2B cfg = %+v err=%v", dynCfg, err)
	}

	// Verify connection statuses include both dynamic E2B cluster and SkyBot builtin cluster.
	listed, err := in.sandboxCatalogService.ListInstances(t.Context(), admin)
	if err != nil {
		t.Fatalf("ListInstances: %v", err)
	}
	statusByID := make(map[string]string, len(listed))
	for _, item := range listed {
		statusByID[item.ID] = item.ConnectionStatus
	}
	for _, wantMounted := range []string{builtinMountedInstanceID(), defaultE2BTaskClusterID, defaultE2BAgentsClusterID, "e2b-cube"} {
		if statusByID[wantMounted] != sandboxcatalog.ConnectionMounted {
			t.Fatalf("cluster %s connectionStatus = %q, want mounted (all=%v)", wantMounted, statusByID[wantMounted], statusByID)
		}
	}

	// Switch Task Flow & Automations to the dynamic E2B cluster.
	runtimeCat, err := in.sandboxRuntimeService.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	runtimeCat.Workflow.ClusterIDs = []string{defaultE2BTaskClusterID, "e2b-cube"}
	runtimeCat.Workflow.ClusterID = "e2b-cube"
	runtimeCat.Agents.ClusterIDs = []string{defaultE2BAgentsClusterID, "e2b-cube"}
	runtimeCat.Agents.ClusterID = "e2b-cube"
	if _, err := in.sandboxRuntimeService.Save(t.Context(), admin, sandboxsettings.SaveRequest{
		Catalog: runtimeCat, ExpectedRevision: runtimeCat.Revision,
	}); err != nil {
		t.Fatalf("Save runtime catalog with e2b-cube: %v", err)
	}

	dynTaskSel, err := resolvers.resolveTaskRuntime(t.Context(), remotetask.CreateRequest{WorkspaceID: "ws-e2b-dyn"})
	if err != nil || dynTaskSel.ProviderInstanceID != "e2b-cube" {
		t.Fatalf("dynamic resolveTaskRuntime = %+v err=%v", dynTaskSel, err)
	}
	catSel, err := sandboxes.resolveSandbox(t.Context(), sandboxcatalog.MatchRequest{
		WorkspaceID: "ws-e2b-dyn", Platform: "linux/" + goruntime.GOARCH, InstanceID: "e2b-cube",
	}, dynTaskSel)
	if err != nil || catSel.InstanceID != "e2b-cube" {
		t.Fatalf("dynamic resolveSandbox = %+v err=%v", catSel, err)
	}

	autoReq := automation.ExecuteRequest{
		RunID: "automation-dyn-route-1",
		Revision: automation.Revision{
			Definition: automation.Definition{
				ID: "def-dyn", WorkspaceID: "ws-e2b-dyn", RunAs: "user-1",
				Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "n1", Prompt: "run"}}},
			},
		},
	}
	if _, err := rt.worker.Start(t.Context(), autoReq); err != nil {
		t.Fatalf("worker.Start on dynamic e2b-cube: %v", err)
	}
	storedRun, err := rt.store.GetRun(t.Context(), "ws-e2b-dyn", autoReq.RunID)
	if err != nil || storedRun.Spec.ClusterID != "e2b-cube" {
		t.Fatalf("stored automation run ClusterID = %q err=%v, want e2b-cube", storedRun.Spec.ClusterID, err)
	}

	// Disabling e2b-cube must fail closed on new Automation runs.
	disabledInst := dynInstance
	disabledInst.State = sandboxcatalog.InstanceDisabled
	if _, err := in.sandboxCatalogService.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{
		Instance: disabledInst, ExpectedRevision: dynInstance.Revision,
	}); err != nil {
		t.Fatalf("disable e2b-cube: %v", err)
	}
	failReq := autoReq
	failReq.RunID = "automation-dyn-route-disabled"
	if _, err := rt.worker.Start(t.Context(), failReq); err == nil {
		t.Fatal("expected worker.Start to fail closed when dynamic e2b-cube is disabled")
	}
}
