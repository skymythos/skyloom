package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestStageNodeMaterializationInjectsPlatformCLIAndSystemSkills(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	written := make(map[string]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/files" {
			w.WriteHeader(http.StatusOK)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		written[r.URL.Query().Get("path")] = string(raw)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	envs := map[string]string{}
	opts := RemoteACPOptions{
		Client: client,
		Target: e2bclient.EnvdTarget{DirectURL: srv.URL},
		Node: NodeSpec{
			ID:        "node-1",
			RuntimeID: "deepseek",
			WorkDir:   "/workspace/repo",
			Materialize: &NodeMaterializationSpec{
				PlatformCLI: &PlatformCLIAccess{
					Endpoint: "https://cp.internal/internal/v1/platform-cli",
					Token:    "cli-secret-token-value",
				},
				MemorySnapshots: []store.SnapshotFile{{
					MountAlias:  "personal",
					VirtualPath: "MEMORY.md",
					Content:     "# Core Memory",
				}},
			},
		},
	}
	if _, err := stageNodeMaterialization(t.Context(), opts, "/tmp/fusion-runtime/r1/node-1", envs); err != nil {
		t.Fatalf("stageNodeMaterialization: %v", err)
	}
	if envs["SKYMYTHOS_CLI_ENDPOINT"] != "https://cp.internal/internal/v1/platform-cli" || envs["SKYMYTHOS_CLI_TOKEN"] != "cli-secret-token-value" {
		t.Fatalf("missing SKYMYTHOS CLI envs: %#v", envs)
	}
	if envs["DSH_HOME"] != "/tmp/fusion-runtime/r1/node-1" {
		t.Fatalf("expected DSH_HOME set to configDir, got %q", envs["DSH_HOME"])
	}
	mu.Lock()
	defer mu.Unlock()
	for _, bundle := range systemskills.DefaultBundles() {
		skillPath := "/tmp/fusion-runtime/r1/node-1/skills/" + bundle.Name + "/SKILL.md"
		if strings.TrimSpace(written[skillPath]) == "" {
			t.Fatalf("expected default skill materialized at %s", skillPath)
		}
	}
	if !strings.Contains(written["/tmp/fusion-runtime/r1/node-1/AGENTS.md"], "skymythos-platform-cli") {
		t.Fatalf("expected AGENTS.md instructions materialized, got %q", written["/tmp/fusion-runtime/r1/node-1/AGENTS.md"])
	}
	if !strings.Contains(written["/workspace/repo/.fusion/memory/personal/MEMORY.md"], "# Core Memory") {
		t.Fatalf("expected memory snapshot written to workspace, got %q", written["/workspace/repo/.fusion/memory/personal/MEMORY.md"])
	}
	applyDeepSeekForwardEnv("deepseek", opts, envs)
	for _, key := range []string{"SKYMYTHOS_CLI_ENDPOINT", "SKYMYTHOS_CLI_TOKEN"} {
		if !strings.Contains(envs[dshForwardEnvVar], key) {
			t.Fatalf("expected %s in %s=%q", key, dshForwardEnvVar, envs[dshForwardEnvVar])
		}
	}
	if !shouldCleanupMaterializedDir(opts) {
		t.Fatal("expected shouldCleanupMaterializedDir true when PlatformCLI is set")
	}
}

func TestStageNodeMaterializationSessionDomainSkipsSystemSkillsAndWritesEmployeeInstructions(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	written := make(map[string]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files" {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			written[r.URL.Query().Get("path")] = string(raw)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	envs := map[string]string{}
	opts := RemoteACPOptions{
		Client: client,
		Target: e2bclient.EnvdTarget{DirectURL: srv.URL},
		domain: DomainSession,
		Node: NodeSpec{
			ID:        "agent",
			RuntimeID: "deepseek",
			WorkDir:   "/workspace/session",
			Model:     ModelSpec{RuntimeID: "deepseek", Instructions: "你是财务查账专员。"},
			Materialize: &NodeMaterializationSpec{
				Packages: []SkillPackageSpec{
					{Kind: "skill", Name: "billing-audit"},
					{Kind: "cli", Name: "helper-cli"},
				},
				PlatformCLI: &PlatformCLIAccess{
					Endpoint: "https://cp.internal/internal/v1/platform-cli",
					Token:    "cli-session-token",
				},
			},
		},
	}
	if _, err := stageNodeMaterialization(t.Context(), opts, "/tmp/fusion-runtime/s1/agent", envs); err != nil {
		t.Fatalf("stageNodeMaterialization: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for pathKey := range written {
		if strings.Contains(pathKey, "/skills/skymythos-") {
			t.Fatalf("unexpected unrelated system skill written in DomainSession: %s", pathKey)
		}
	}
	gotInstructions := written["/tmp/fusion-runtime/s1/agent/AGENTS.md"]
	if !strings.Contains(gotInstructions, "你是财务查账专员。") ||
		!strings.Contains(gotInstructions, ".agents/skills/billing-audit/SKILL.md") ||
		!strings.Contains(gotInstructions, "0 次工具调用") ||
		strings.Contains(gotInstructions, "helper-cli") ||
		strings.Contains(gotInstructions, "skymythos-codegraph") {
		t.Fatalf("expected clean session instructions with exact bound skill path, got %q", gotInstructions)
	}
}

func TestPlatformCLISecretPersistenceAndRedaction(t *testing.T) {
	t.Parallel()
	store := NewMemorySecretStore(newTestSecretCipher(t))
	spec := RunSpec{
		WorkspaceID: "ws-cli",
		RunID:       "run-cli",
		Domain:      DomainAutomation,
		ActorUserID: "user-1",
		ClusterID:   "c1",
		Nodes: []NodeSpec{{
			ID: "n1",
			Materialize: &NodeMaterializationSpec{
				PlatformCLI: &PlatformCLIAccess{
					Endpoint: "http://cp/internal/v1/platform-cli",
					Token:    "tok-super-secret-123",
				},
			},
		}},
	}
	redacted := spec.RedactedCopy()
	if redacted.Nodes[0].Materialize != nil {
		t.Fatal("expected RedactedCopy to strip Materialize")
	}
	if err := store.SaveRunSecrets(t.Context(), spec); err != nil {
		t.Fatalf("SaveRunSecrets: %v", err)
	}
	hydrated := spec.RedactedCopy()
	if err := store.HydrateRunSpec(t.Context(), &hydrated); err != nil {
		t.Fatalf("HydrateRunSpec: %v", err)
	}
	got := hydrated.Nodes[0].Materialize
	if got == nil || got.PlatformCLI == nil || got.PlatformCLI.Token != "tok-super-secret-123" || got.PlatformCLI.Endpoint != "http://cp/internal/v1/platform-cli" {
		t.Fatalf("hydrated PlatformCLI mismatch: %+v", got)
	}
	sanitizer := wrapMaterializationSanitizer(nil, RemoteACPOptions{Node: hydrated.Nodes[0]})
	rec, err := sanitizer(transcriptstore.EventRecord{Payload: []byte("token=tok-super-secret-123")})
	if err != nil || strings.Contains(string(rec.Payload), "tok-super-secret-123") {
		t.Fatalf("expected PlatformCLI token redacted, got %q, err=%v", rec.Payload, err)
	}
}

func TestOrchestratorSubmitRunAttachesPlatformCLI(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	secrets := NewMemorySecretStore(newTestSecretCipher(t))
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "c1",
		DefaultTemplate: "tpl-auto",
		ClientConfig:    e2bclient.Config{APIURL: "http://127.0.0.1:0"},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	var called int
	orch, err := NewOrchestrator(Config{
		Pool:    pool,
		Store:   store,
		Secrets: secrets,
		Blobs:   transcriptstore.NewMemoryBlobSink(),
		AttachPlatformCLI: func(_ context.Context, spec *RunSpec) error {
			called++
			spec.Nodes[0].Materialize = &NodeMaterializationSpec{
				PlatformCLI: &PlatformCLIAccess{Endpoint: "http://internal/platform-cli", Token: "attached-token-999"},
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	spec := RunSpec{
		WorkspaceID: "ws-att",
		RunID:       "run-att",
		Domain:      DomainAutomation,
		ActorUserID: "user-att",
		ClusterID:   "c1",
		Nodes:       []NodeSpec{{ID: "n1", RuntimeID: "claude"}},
	}
	if _, err := orch.SubmitRun(t.Context(), spec); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if called != 1 {
		t.Fatalf("AttachPlatformCLI calls = %d, want 1", called)
	}
	rec, err := store.GetRun(t.Context(), "ws-att", "run-att")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if err := secrets.HydrateRunSpec(t.Context(), &rec.Spec); err != nil {
		t.Fatalf("HydrateRunSpec: %v", err)
	}
	mat := rec.Spec.Nodes[0].Materialize
	if mat == nil || mat.PlatformCLI == nil || mat.PlatformCLI.Token != "attached-token-999" {
		t.Fatalf("expected hydrated PlatformCLI on submitted run, got %+v", mat)
	}
}

func TestTaskRequirementValidationAndStaging(t *testing.T) {
	content := `{"goal":"approved private task"}`
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])
	node := NodeSpec{ID: "node", TaskRequirementDigest: digest, Materialize: &NodeMaterializationSpec{TaskRequirement: content}}
	if err := validateTaskRequirement(node); err != nil {
		t.Fatal(err)
	}
	invalid := node
	invalid.Materialize = nil
	if err := validateTaskRequirement(invalid); err == nil {
		t.Fatal("missing material accepted")
	}
	invalid = node
	invalid.Materialize = &NodeMaterializationSpec{TaskRequirement: "different"}
	if err := validateTaskRequirement(invalid); err == nil {
		t.Fatal("changed material accepted")
	}
	invalid = node
	invalid.CommandOverride = []string{"sh"}
	if err := validateTaskRequirement(invalid); err == nil {
		t.Fatal("non-ACP command accepted")
	}
	var uploaded string
	var commands int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			raw, _ := io.ReadAll(r.Body)
			uploaded = string(raw)
			if r.URL.Query().Get("path") != "/tmp/fusion-runtime/task/node/task-requirement.pending" {
				t.Errorf("unexpected requirement path %s", r.URL.Query().Get("path"))
			}
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			commands++
			raw, _ := json.Marshal(map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
			frame, _ := e2bclient.EncodeConnectFrame(0, raw)
			w.Header().Set("Content-Type", "application/connect+json")
			_, _ = w.Write(frame)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	opts := RemoteACPOptions{Client: client, Target: e2bclient.EnvdTarget{DirectURL: srv.URL}, Node: node}
	if err = stageTaskRequirement(t.Context(), opts, "/tmp/fusion-runtime/task/node"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(uploaded, content) || commands != 2 {
		t.Fatalf("requirement staging failed: commands=%d", commands)
	}
}

func TestTaskRequirementDispatchFailsClosed(t *testing.T) {
	called := false
	orchestrator := &Orchestrator{cfg: Config{NodeExecutor: func(context.Context, RunRecord, *e2bclient.Client, e2bclient.EnvdTarget, NodeSpec) (NodeResult, error) {
		called = true
		return NodeResult{State: string(StateCompleted)}, nil
	}}}
	node := NodeSpec{ID: "node", TaskRequirementDigest: "required"}
	run := orchestrator.prepareDAGNode(RunRecord{}, RunSpec{}, nil, e2bclient.EnvdTarget{}, node, nil, newWorkDirLocks(), func() bool { return false })
	if got := run(t.Context()); got.State != string(StateFailed) || called {
		t.Fatalf("custom executor ran without material: %+v", got)
	}
	orchestrator.defaultNodeExecution = true
	run = orchestrator.prepareDAGNode(RunRecord{}, RunSpec{}, nil, e2bclient.EnvdTarget{}, node, nil, newWorkDirLocks(), func() bool { return false })
	if got := run(t.Context()); got.State != string(StateFailed) || called {
		t.Fatalf("missing material was dispatched: %+v", got)
	}
}
