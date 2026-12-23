package remotetask

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func gatewayTaskConfig(t *testing.T, lock sandbox.CapabilityLock, payload artifactruntime.Payload) (Config, *fakeProvider) {
	t.Helper()
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker}
	runner := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	return Config{
		AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: newMemoryRecordRepository(), SecretLeases: broker,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		ResolveTaskCapabilities: func(context.Context, CreateRequest, string) (CapabilityResolution, error) {
			return CapabilityResolution{Lock: lock}, nil
		},
		ResolveArtifactConfiguration: func(context.Context, CreateRequest, string, artifactruntime.Selection) (artifactruntime.Payload, error) {
			return payload, nil
		},
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	}, provider
}

func TestTaskMaterializesGatewayAddressBeforeValidatingLock(t *testing.T) {
	const id = "0c117b34-2560-4cb3-a6ef-636a74829775"
	const token = "gateway-management-token"
	prepared := api.Prepared{ConnectionID: strings.Repeat("e", 64), Headers: map[string]string{"Authorization": "Bearer gateway-lease"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/bindings" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(prepared)
	}))
	defer server.Close()
	origin := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	prepared.URL = origin + "/mcp/" + prepared.ConnectionID
	t.Setenv("FUSION_MCP_GATEWAY_URL", origin)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", token)
	client, err := mcpgateway.New(origin, token)
	if err != nil {
		t.Fatal(err)
	}
	returned, err := client.Prepare(t.Context(), api.BindingRequest{OwnerUserID: "user-a", WorkspaceID: "platform-engineering", EnvironmentID: "default", AssetID: id, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	content, err := mcpgateway.RuntimeContent("tickets", returned)
	if err != nil {
		t.Fatal(err)
	}
	binding := artifactruntime.Binding{Kind: "mcp", ID: id, Version: "1.0.0", TemplateVersion: "1.0.0"}
	payload := artifactruntime.Payload{EnvironmentID: "default", Configurations: []artifactruntime.Configuration{{Binding: binding, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), MCPGateway: true, Content: content}}}
	lock := sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, RemoteMCP: []sandbox.RemoteMCPLock{{ID: id, ServerName: "tickets", Version: "1.0.0", MCPGateway: true, Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true}}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "understand", MCP: []string{id}}}}
	for _, name := range []string{"prepared", "missing configuration", "untrusted origin", "invalid topology"} {
		t.Run(name, func(t *testing.T) { testGatewayTaskCreation(t, name, lock, payload) })
	}
}

func testGatewayTaskCreation(t *testing.T, name string, lock sandbox.CapabilityLock, payload artifactruntime.Payload) {
	t.Helper()
	lock.RemoteMCP = append([]sandbox.RemoteMCPLock(nil), lock.RemoteMCP...)
	switch name {
	case "missing configuration":
		payload.Configurations = nil
	case "untrusted origin":
		t.Setenv("FUSION_MCP_GATEWAY_URL", "https://another-gateway.example")
	case "invalid topology":
		lock.RemoteMCP[0].ProxyPort = 8081
	}
	config, provider := gatewayTaskConfig(t, lock, payload)
	manager, err := New(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	manager.Close()
	request := CreateRequest{IdempotencyKey: name, CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "Gateway", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ArtifactConfiguration: &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: lock.RemoteMCP[0].ID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}}
	lease := gatewayCreationLease(t, manager, request)
	_, err = manager.createTaskPipeline(t.Context(), &lease, lease.Record)
	if name != "prepared" {
		want := map[string]string{"missing configuration": "validate task capability lock", "untrusted origin": "untrusted MCP Gateway", "invalid topology": "conflicts with runner"}[name]
		if err == nil || !strings.Contains(err.Error(), want) || provider.created.SandboxID != "" {
			t.Fatalf("invalid Gateway configuration reached Sandbox: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	frozen := provider.created.Bootstrap.Capabilities
	if frozen.RemoteMCP[0].URL != os.Getenv("FUSION_MCP_GATEWAY_URL")+"/mcp/"+strings.Repeat("e", 64) || sandbox.ValidateCapabilityLock(frozen) != nil {
		t.Fatalf("Gateway address was not materialized: %+v", frozen.RemoteMCP)
	}
	record, err := manager.repository.Get(t.Context(), lease.Record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(record.CapabilityLock, frozen) {
		t.Fatal("persisted lock differs from Sandbox lock")
	}
	encoded, _ := json.Marshal(record.CapabilityLock)
	if strings.Contains(string(encoded), "gateway-lease") {
		t.Fatal("Gateway credential persisted in capability lock")
	}
	testGatewayReplacement(t, manager, record)
}

func testGatewayReplacement(t *testing.T, manager *Manager, record persistedRecord) {
	t.Helper()
	manager.refreshCapabilities = func(_ context.Context, _ CreateRequest, _ string, frozen sandbox.CapabilityLock) (CapabilityResolution, error) {
		return CapabilityResolution{Lock: frozen}, nil
	}
	refreshed, _, err := manager.prepareFrozenCapabilities(t.Context(), record.Request, record)
	if err != nil || !reflect.DeepEqual(refreshed.Lock, record.CapabilityLock) {
		t.Fatalf("replacement changed the Gateway binding: %v", err)
	}
	for _, endpoint := range []string{os.Getenv("FUSION_MCP_GATEWAY_URL") + "/mcp/" + strings.Repeat("b", 64), ""} {
		changed := record
		changed.CapabilityLock.RemoteMCP = append([]sandbox.RemoteMCPLock(nil), record.CapabilityLock.RemoteMCP...)
		changed.CapabilityLock.RemoteMCP[0].URL = endpoint
		if _, _, err := manager.prepareFrozenCapabilities(t.Context(), record.Request, changed); err == nil {
			t.Fatal("replacement accepted a different or missing frozen Gateway address")
		}
	}
}

func gatewayCreationLease(t *testing.T, manager *Manager, request CreateRequest) creationLease {
	t.Helper()
	digest, err := creationRequestSHA256(request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.creationRepository.AcceptCreation(t.Context(), creationAcceptRequest{Record: persistedRecord{TaskID: "task-gateway", WorkspaceID: request.WorkspaceID, SandboxID: "sandbox-gateway", Request: request, RuntimeGeneration: 1}, RunID: "run-gateway", IdempotencyKey: request.IdempotencyKey, RequestSHA256: digest, InitialStep: string(CreationAccepted)})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := manager.creationRepository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return lease
}
