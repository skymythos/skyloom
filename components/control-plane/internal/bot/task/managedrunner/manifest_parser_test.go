package managedrunner_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestStartExecutionParsesStrictMultiStageManifestYAML(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-task-pool",
		ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	secrets := managed.NewMemorySecretStore(nil)
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(), Secrets: secrets,
	})
	client, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool:         pool,
		Orchestrator: orch,
		ClusterID:    "e2b-task-pool",
		SandboxID:    "sbx-1",
		ResolveModelKey: func(envName string) string {
			if envName == "FUSION_LLM_GATEWAY_API_KEY" {
				return "sk-resolved"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	manifestYAML := []byte(`apiVersion: execution.fusion.io/v1alpha1
kind: AgentExecutionManifest
metadata:
  id: mf-1
  revision: 1
  taskId: task-yaml-1
  workspaceId: ws-yaml
  createdByUserId: usr-1
  generatedAt: "2026-11-18T10:00:00Z"
spec:
  platform:
    observability:
      mode: full
  task:
    title: Build feature
    workspace: /workspace
    sandbox:
      services:
        codeServer:
          listenAddress: 127.0.0.1
          port: 13337
          workspace: /workspace
        terminal:
          listenAddress: 127.0.0.1
          port: 17681
          transport: websocket
          workingDirectory: /workspace
    repository:
      repositoryId: repo-1
      provider: github
      cloneUrl: https://git.example/org/app.git
      baseBranch: main
      deliveryBranch: fusion/task-yaml-1
      cloneBasePath: /workspace/repo
      authentication:
        type: bearer
        tokenFromSystemEnv: GIT_TOKEN
    requirement:
      title: Build feature
  flow:
    source:
      kind: workflow
      name: default-flow
      version: v1
    policy:
      taskBudget: {}
      recovery:
        maxAttemptsPerStage: 1
        maxRetriesPerAttempt: 0
        maxReworksPerTarget: 2
        maxTotalReworks: 3
        maxGateRepairsPerAttempt: 2
      failure:
        blockDependentStages: true
        continueIndependentBranches: false
    worknodes:
      - id: plan
        displayName: Plan
        workspace: /workspace/worknodes/plan
        workspaceLayout: fusion.stage-workspace/v1
        outputs:
          - name: plan
            type: markdown
            path: plan.md
            required: true
        agent:
          model:
            provider: openai
            name: gpt-5-codex
            profile: default
            protocol: openai-responses
            gateway:
              id: gw-1
              revision: 1
              credentialRevision: 1
              address: https://llm.internal/v1
              apiKeyFromSystemEnv: FUSION_LLM_GATEWAY_API_KEY
          runtime:
            name: codex
            version: "1.0"
            profile:
              name: default
              version: "1"
            adapter:
              name: codex
              version: "1"
            resolution:
              resolvedBy: control-plane
              mapping: default
              mappingRevision: "1"
              modelKey: gpt-5-codex
            settings:
              sessionMode: acp
              subagentsEnabled: false
        prompt: Produce plan
        attemptBudget:
          timeout: ""
        interaction:
          questions:
            enabled: true
            timeout: PT24H
            onTimeout: fail-task
          approval:
            enabled: false
      - id: implement
        displayName: Implement
        dependsOn: [plan]
        workspace: /workspace/worknodes/implement
        workspaceLayout: fusion.stage-workspace/v1
        outputs:
          - name: review_gate
            type: json
            mediaType: application/json
            path: review.json
            schemaRef: fusion.review-gate/v1
            schemaDigest: 0000000000000000000000000000000000000000000000000000000000000000
            gateKind: review
            required: false
        agent:
          model:
            provider: openai
            name: gpt-5-codex
            profile: default
            protocol: openai-responses
            gateway:
              id: gw-1
              revision: 1
              credentialRevision: 1
              address: https://llm.internal/v1
              apiKeyFromSystemEnv: FUSION_LLM_GATEWAY_API_KEY
          runtime:
            name: codex
            version: "1.0"
            profile:
              name: default
              version: "1"
            adapter:
              name: codex
              version: "1"
            resolution:
              resolvedBy: control-plane
              mapping: default
              mappingRevision: "1"
              modelKey: gpt-5-codex
            settings:
              sessionMode: acp
              subagentsEnabled: false
        prompt: Implement solution
        attemptBudget:
          timeout: ""
        interaction:
          questions:
            enabled: false
          approval:
            enabled: true
            timeout: PT1H
            onTimeout: fail-task
        completionApproval:
          artifact: review_gate
          timeout: PT1H
          onTimeout: fail-task
        unitGate:
          shell: sh
          command: go test ./...
`)
	sum := sha256.Sum256(manifestYAML)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	// Tampered digest fails strict verification.
	if _, err := client.StartExecution(t.Context(), runnerport.StartExecutionRequest{
		Spec: runnerport.FrozenExecutionSpec{ManifestYAML: manifestYAML, ManifestSHA256: "sha256:bad"},
	}); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("expected ErrInvalidRequest on digest mismatch, got %v", err)
	}

	request := runnerport.StartExecutionRequest{
		Spec:        runnerport.FrozenExecutionSpec{ManifestYAML: manifestYAML, ManifestSHA256: digest},
		Publish:     runnerport.PublishConfig{Provider: "github", BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", GitToken: "task-owner-token"},
		ModelAPIKey: "task-owner-model-key",
	}
	input := `{"approved":"private requirement"}`
	customOrchestrator, err := managed.NewOrchestrator(managed.Config{Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(), NodeExecutor: func(context.Context, managed.RunRecord, *e2bclient.Client, e2bclient.EnvdTarget, managed.NodeSpec) (managed.NodeResult, error) {
		return managed.NodeResult{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	customClient, err := managedrunner.NewClient(managedrunner.ClientConfig{Pool: pool, Orchestrator: customOrchestrator, ClusterID: "e2b-task-pool", SandboxID: "sbx-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = customClient.Close() }()
	if _, err := customClient.StartExecutionWithTaskRequirement(t.Context(), request, "ws-yaml", "task-yaml-1", input); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("custom executor accepted task requirement: %v", err)
	}
	if _, err := client.StartExecutionWithTaskRequirement(t.Context(), request, "other", "task-yaml-1", input); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("foreign scope accepted: %v", err)
	}
	res, err := client.StartExecutionWithTaskRequirement(t.Context(), request, "ws-yaml", "task-yaml-1", input)
	if err != nil || res.TaskID != "task-yaml-1" {
		t.Fatalf("StartExecution = %#v err=%v", res, err)
	}
	rec, err := orch.GetRun(t.Context(), "ws-yaml", "task-yaml-1")
	if err != nil || len(rec.Spec.Nodes) != 2 || rec.Spec.Nodes[1].DependsOn[0] != "plan" {
		t.Fatalf("expected 2-stage DAG in RunSpec, got %#v err=%v", rec, err)
	}
	if rec.Spec.Nodes[0].AwaitApproval {
		t.Fatal("allowing questions must not require approval after the agent completes")
	}
	if !rec.Spec.Nodes[1].AwaitApproval || rec.Spec.Nodes[1].MaxGateRepairs != 2 || len(rec.Spec.Nodes[1].GateCommand) != 3 || len(rec.Spec.Nodes[1].GateOutputs) != 1 || rec.Spec.Nodes[1].GateOutputs[0].GateKind != "review" {
		t.Fatalf("expected gate & approval flags on worknode 2, got %#v", rec.Spec.Nodes[1])
	}
	if rec.Spec.Rework.MaxReworksPerTarget != 2 || rec.Spec.Rework.MaxTotalReworks != 3 {
		t.Fatalf("expected rework policy (2,3), got %+v", rec.Spec.Rework)
	}
	encoded, err := json.Marshal(rec.Spec)
	if err != nil || strings.Contains(string(encoded), input) || rec.Spec.Nodes[0].TaskRequirementDigest == "" {
		t.Fatalf("requirement leaked or missing digest: %s %v", encoded, err)
	}
	if _, err := client.StartExecutionWithTaskRequirement(t.Context(), request, "ws-yaml", "task-yaml-1", `{"approved":"changed"}`); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("changed requirement reused run: %v", err)
	}
	resume := runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-yaml", TaskID: "task-yaml-1"}, Command: runnerport.ResumeStageCommand{WorkNodeID: "plan"}}
	if _, err := client.ApplyResumeWithTaskMaterial(t.Context(), resume, request, `{"approved":"changed"}`); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("changed requirement resumed run: %v", err)
	}
	resume.WorkspaceID = "other"
	if _, err := client.ApplyResumeWithTaskMaterial(t.Context(), resume, request, input); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("cross-workspace resume accepted: %v", err)
	}
	if rec.Spec.Nodes[0].Model.APIKey != "" {
		t.Fatalf("expected RunRecord.Spec JSON-safe without leaked APIKey")
	}
	if rec.Spec.Git.AuthHeader != "" {
		t.Fatal("Git authorization was retained in the public run spec")
	}
	if err := secrets.HydrateRunSpec(t.Context(), &rec.Spec); err != nil {
		t.Fatal(err)
	}
	for _, node := range rec.Spec.Nodes {
		if node.Materialize == nil || node.Materialize.TaskRequirement != input || !strings.Contains(node.Prompt, "task-requirement.json") {
			t.Fatal("approved requirement was not restored")
		}
		if node.Model.APIKey != "task-owner-model-key" {
			t.Fatal("expected run-secret storage to recover the Task owner's model key")
		}
	}
	if rec.Spec.Git.AuthHeader != "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:task-owner-token")) {
		t.Fatal("restored checkout credential does not match the frozen GitHub repository and Task owner")
	}
	if !rec.Spec.RetainSandboxOnExit || rec.Spec.InitialSandboxID != "sbx-1" {
		t.Fatalf("expected RetainSandboxOnExit and InitialSandboxID preserved, got %#v", rec.Spec)
	}
}

func TestStartExecutionMapsStageEnvironmentAndMCPServers(t *testing.T) {
	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-task-pool",
		ClientConfig: e2bclient.Config{APIURL: "http://127.0.0.1:1"},
	})
	var captured managed.RunSpec
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{}, nil
		},
	})
	t.Setenv("TEST_MCP_TOKEN", "mcp-secret-99")
	client, _ := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-task-pool", SandboxID: "sbx-env",
		ResolveModelKey: func(envName string) string {
			if envName == "TEST_MCP_TOKEN" {
				return "mcp-secret-99"
			}
			return "sk-m"
		},
	})
	defer func() { _ = client.Close() }()

	yamlSpec := []byte(`apiVersion: execution.fusion.io/v1alpha1
kind: AgentExecutionManifest
metadata:
  id: mf-env
  revision: 1
  taskId: task-env-1
  workspaceId: ws-env
  createdByUserId: usr-1
  generatedAt: "2026-11-18T10:00:00Z"
spec:
  platform:
    observability:
      mode: full
  task:
    title: Test env and mcp
    workspace: /workspace
    sandbox:
      services:
        codeServer:
          listenAddress: 127.0.0.1
          port: 13337
          workspace: /workspace
        terminal:
          listenAddress: 127.0.0.1
          port: 17681
          transport: websocket
          workingDirectory: /workspace
    repository:
      repositoryId: repo-1
      provider: github
      cloneUrl: https://git.example/org/app.git
      baseBranch: main
      deliveryBranch: fusion/task-env-1
      cloneBasePath: /workspace/repo
      authentication:
        type: bearer
        tokenFromSystemEnv: GIT_TOKEN
    requirement:
      title: Test env and mcp
  flow:
    source:
      kind: workflow
      name: default-flow
      version: v1
    policy:
      taskBudget: {}
      recovery:
        maxAttemptsPerStage: 1
        maxRetriesPerAttempt: 0
        maxReworksPerTarget: 0
        maxTotalReworks: 0
        maxGateRepairsPerAttempt: 0
      failure:
        blockDependentStages: true
        continueIndependentBranches: false
    worknodes:
      - id: work
        displayName: Work
        workspace: /workspace/worknodes/work
        workspaceLayout: fusion.stage-workspace/v1
        outputs:
          - name: diff
            type: diff
            path: diff.patch
            required: false
        environment:
          - name: STATIC_ENV
            value: hello
          - name: DYN_ENV
            valueFromSystemEnv: TEST_MCP_TOKEN
        mcpServers:
          - name: github
            transport: http
            address: https://mcp.example/gh
            authentication:
              type: bearer
              tokenFromSystemEnv: TEST_MCP_TOKEN
            headers:
              X-Custom:
                value: val1
        agent:
          model:
            provider: openai
            name: gpt-5-codex
            profile: default
            protocol: openai-responses
            gateway:
              id: gw-1
              revision: 1
              credentialRevision: 1
              address: https://llm.internal/v1
              apiKeyFromSystemEnv: OPENAI_API_KEY
          runtime:
            name: codex
            version: "1.0"
            profile:
              name: default
              version: "1"
            adapter:
              name: codex
              version: "1"
            resolution:
              resolvedBy: control-plane
              mapping: default
              mappingRevision: "1"
              modelKey: gpt-5-codex
            settings:
              sessionMode: acp
              subagentsEnabled: false
        prompt: run
        attemptBudget:
          timeout: ""
        interaction:
          questions:
            enabled: false
          approval:
            enabled: false
`)
	_ = captured
	sum := sha256.Sum256(yamlSpec)
	if _, err := client.StartExecution(t.Context(), runnerport.StartExecutionRequest{
		Spec: runnerport.FrozenExecutionSpec{ManifestYAML: yamlSpec, ManifestSHA256: "sha256:" + hex.EncodeToString(sum[:])},
	}); err != nil {
		t.Fatalf("StartExecution: %v", err)
	}
	rec, err := orch.GetRun(t.Context(), "ws-env", "task-env-1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if rec.SandboxID != "sbx-env" || rec.SandboxIncarnation != 1 || rec.Spec.Nodes[0].Env != nil || rec.Spec.Nodes[0].Materialize != nil {
		t.Fatalf("expected InitialSandboxID bound cleanly and transient secrets stripped from RunRecord.Spec, got %#v", rec)
	}
}
