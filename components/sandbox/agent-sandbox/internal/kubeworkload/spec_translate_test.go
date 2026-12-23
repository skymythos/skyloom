package kubeworkload_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsandbox "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox"
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPreparedSecretsUseMinimumRecipients(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	runner, _ := broker.Issue(t.Context(), "runner:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_RUNNER_TOKEN": []byte("runner-secret")})
	git, _ := broker.Issue(t.Context(), "git:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_GIT_TOKEN": []byte("git-secret")})
	mcp, _ := broker.Issue(t.Context(), "mcp:public/search", time.Minute, true, sandbox.SecretMaterial{"SEARCH_API_KEY": []byte("mcp-secret")})
	spec := validTranslationSpec()
	spec.Bootstrap.Repository.GitLease = &git
	spec.Bootstrap.SecretLeases = []sandbox.SecretLeaseRef{runner, git, mcp}
	spec.Bootstrap.Capabilities = sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, LocalMCP: []sandbox.LocalMCPLock{{ID: "public/search", ServerName: "search", Version: "1.0.0", Image: "registry.example/search@sha256:" + strings.Repeat("b", 64), Transport: "streamable-http", Port: 9000, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"api"}}}, ConnectorBindings: []sandbox.ConnectorBindingLock{{CapabilityID: "public/search", Slot: "api", ConnectorID: "search", Revision: 1}}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "code", MCP: []string{"public/search"}}}}
	task, err := kubeworkload.TranslateTopology(spec)
	if err != nil {
		t.Fatal(err)
	}
	preparation, err := kubeworkload.PrepareSpecSecrets(t.Context(), spec, broker, &task)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.CommitBatch(t.Context(), preparation.ID); err != nil {
		t.Fatal(err)
	}
	if task.BaseBranch != "main" || task.BaseRevision != spec.Bootstrap.Repository.BaseRevision {
		t.Fatalf("repository branch/revision conflated: branch=%q revision=%q", task.BaseBranch, task.BaseRevision)
	}
	if task.SecretData["FUSION_RUNNER_TOKEN"] != "runner-secret" || !hasSecretBinding(task.SecretEnv, "FUSION_RUNNER_TOKEN") {
		t.Fatalf("runner recipient = %#v / %#v", task.SecretData, task.SecretEnv)
	}
	if !hasSecretBinding(task.InitSecretEnv, "FUSION_GIT_TOKEN") || hasSecretBinding(task.SecretEnv, "FUSION_GIT_TOKEN") {
		t.Fatalf("git recipient = runner %#v init %#v", task.SecretEnv, task.InitSecretEnv)
	}
	if !hasSecretBinding(task.MCPSecretEnv["public/search"], "SEARCH_API_KEY") || hasSecretBinding(task.SecretEnv, "SEARCH_API_KEY") {
		t.Fatalf("MCP recipient = %#v", task.MCPSecretEnv)
	}
	if _, err := broker.Exchange(t.Context(), runner, runner.Audience); err != sandbox.ErrSecretLeaseConsumed {
		t.Fatalf("runner lease replay error = %v", err)
	}
}

func TestProviderCreateIsIdempotentWithoutReplayingOneTimeLeases(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	runner, _ := broker.Issue(t.Context(), "runner:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_RUNNER_TOKEN": []byte("runner-secret")})
	git, _ := broker.Issue(t.Context(), "git:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_GIT_TOKEN": []byte("git-secret")})
	spec := validTranslationSpec()
	spec.Bootstrap.Repository.GitLease = &git
	spec.Bootstrap.SecretLeases = []sandbox.SecretLeaseRef{runner, git}
	objects := make(map[string][]byte)
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			body, exists := objects[request.URL.Path]
			if !exists {
				http.NotFound(writer, request)
				return
			}
			_, _ = writer.Write(body)
		case http.MethodPost:
			posts++
			body, _ := io.ReadAll(request.Body)
			var object map[string]any
			_ = json.Unmarshal(body, &object)
			name := object["metadata"].(map[string]any)["name"].(string)
			objects[request.URL.Path+"/"+name] = body
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	adapter, err := agentsandbox.New(agentsandbox.Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: spec.Bootstrap.Runtime.Image, SecretLeases: broker})
	if err != nil {
		t.Fatal(err)
	}
	first, err := adapter.Create(t.Context(), spec)
	if err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	second, err := adapter.Create(t.Context(), spec)
	if err != nil {
		t.Fatalf("repeated Create() error = %v", err)
	}
	if posts != 4 || first.SpecDigest == "" || second.SpecDigest != first.SpecDigest {
		t.Fatalf("posts=%d handles=%#v/%#v", posts, first, second)
	}
	delete(objects, "/api/v1/namespaces/fusion/secrets/fusion-task-sandbox-42")
	sandboxPath := "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-sandbox-42"
	var runningSandbox map[string]any
	_ = json.Unmarshal(objects[sandboxPath], &runningSandbox)
	runningSandbox["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
	objects[sandboxPath], _ = json.Marshal(runningSandbox)
	if _, err := adapter.Create(t.Context(), spec); err != nil {
		t.Fatalf("reuse ready Sandbox after Secret sealing: %v", err)
	}
	if posts != 5 {
		t.Fatalf("Network reconcile posts = %d, want 5 total", posts)
	}
	conflicting := spec
	conflictRunner, _ := broker.Issue(t.Context(), "runner:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_RUNNER_TOKEN": []byte("other-runner-secret")})
	conflictGit, _ := broker.Issue(t.Context(), "git:sandbox-42", time.Minute, true, sandbox.SecretMaterial{"FUSION_GIT_TOKEN": []byte("other-git-secret")})
	conflicting.Bootstrap.SecretLeases = []sandbox.SecretLeaseRef{conflictRunner, conflictGit}
	conflicting.Bootstrap.Repository.GitLease = &conflictGit
	if _, err := adapter.Create(t.Context(), conflicting); err == nil || !strings.Contains(err.Error(), "different spec") {
		t.Fatalf("conflicting Create() error = %v", err)
	}
	if _, err := broker.Exchange(t.Context(), conflictRunner, conflictRunner.Audience); err != nil {
		t.Fatalf("conflicting Create consumed lease before spec fencing: %v", err)
	}
}

func TestTranslateTopologyPreservesRuntimeEntrypoint(t *testing.T) {
	spec := validTranslationSpec()
	spec.Bootstrap.Runtime.Command = []string{"/usr/local/bin/custom-runner"}
	spec.Bootstrap.Runtime.Args = []string{"serve", "--safe"}
	task, err := kubeworkload.TranslateTopology(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(task.RuntimeCommand, " ") != "/usr/local/bin/custom-runner" || strings.Join(task.RuntimeArgs, " ") != "serve --safe" {
		t.Fatalf("runtime entrypoint = %#v %#v", task.RuntimeCommand, task.RuntimeArgs)
	}
}

func TestTranslateTopologyAcceptsDirectEgress(t *testing.T) {
	spec := validTranslationSpec()
	spec.Bootstrap.Network = sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}
	if _, err := kubeworkload.TranslateTopology(spec); err != nil {
		t.Fatalf("TranslateTopology() error = %v", err)
	}
}

func validTranslationSpec() sandbox.SandboxSpec {
	digest := "sha256:" + strings.Repeat("a", 64)
	return sandbox.SandboxSpec{
		InstallationID: "fusion-local", SandboxID: "sandbox-42", TaskID: "task-42", WorkspaceID: "workspace-a", RuntimeRevision: 7, TemplateRef: "pod-template-v1",
		Resources: sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "500m", "memory": "512Mi"}, Limits: map[string]string{"cpu": "1", "memory": "1Gi"}},
		Bootstrap: sandbox.BootstrapPlan{
			Runtime:    sandbox.RuntimePlan{Image: "registry.example/runner@" + digest, Env: []sandbox.EnvVar{{Name: "FUSION_TASK_EGRESS_PROXY_ADDRESS", Value: "control-plane.fusion.svc:8082"}}},
			Repository: sandbox.RepositoryPlan{BaseBranch: "main", URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseRevision: strings.Repeat("c", 40)},
			Network:    sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowList, AllowedHosts: []string{"github.com:443"}}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute},
		}, RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease},
	}
}

func hasSecretBinding(values []kubeworkload.SecretEnvVar, name string) bool {
	for _, value := range values {
		if value.Name == name && value.SecretKey == name {
			return true
		}
	}
	return false
}
