package workspaceagent_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
)

type projectChainModel struct{}

func (projectChainModel) Open(_ context.Context, _, _, _ string, model native.Model) (native.Model, func(), error) {
	return model, func() {}, nil
}

type projectChainRPC struct{ requests chan native.RunRequest }

func (r projectChainRPC) Call(_ context.Context, request *api.Request) (*api.Response, error) {
	var data any
	switch request.Operation {
	case api.OperationSessionToolsCapabilities:
		data = api.SessionToolsCapabilities{Versions: []int{1, 2}, RuntimeGeneration: 7}
	case "accept":
		r.requests <- *request.Native
		data = api.Acceptance{Turn: api.Turn{ID: request.Native.TurnID}}
	case "get":
		data = api.Detail{Turns: []api.Turn{{ID: request.TurnID, Status: "running"}}}
	default:
		return &api.Response{Error: "invalid"}, nil
	}
	raw, _ := json.Marshal(data)
	return &api.Response{Data: raw}, nil
}

func TestProjectGrantNegotiationThroughRealRPCAndMCP(t *testing.T) {
	f := newThreadToolFixture(t)
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "coordinate", IdempotencyKey: "project-chain", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	var registry *sessionmcp.Registry
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	defer httpServer.Close()
	registry, err = sessionmcp.New(httpServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: &capabilityPrincipalResolver{principal: f.principal}, SessionCapabilities: registry, ProjectTools: f.app}})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	defer rpc.Stop()
	requests := make(chan native.RunRequest, 1)
	api.Register(rpc, projectChainRPC{requests: requests})
	go func() { _ = rpc.Serve(listener) }()
	service, err := workspace.New(workspace.Config{ResolveRuntime: func(context.Context, iam.Principal) (workspace.RuntimeAccess, error) {
		return workspace.RuntimeAccess{RuntimeEndpoint: workspace.RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: projectChainModel{}})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return f.principal, nil })
	client.Authorize = func(context.Context, iam.Principal, string, string, string) error { return nil }
	client.LocalSessionTools = worker.LocalSessionTools
	client.Capabilities = worker.LocalCapabilities
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
	response, err := client.CallAgentConversation(ctx, f.principal.SubjectID, api.Request{Operation: "accept", WorkspaceID: run.WorkspaceID, Accept: &local, Native: &run})
	if err != nil || response.Error != "" {
		t.Fatalf("accept: %+v %v", response, err)
	}
	forwarded := <-requests
	if forwarded.SessionTools == nil || forwarded.SessionTools.Version != native.SessionToolsProjectVersion {
		t.Fatal("v2 grant missing")
	}
	assertProjectChainCatalog(t, forwarded)
}

func assertProjectChainCatalog(t *testing.T, run native.RunRequest) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "project-chain", Version: "1"}, nil)
	endpoint := run.MCPServers[0]
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint.URL, HTTPClient: &http.Client{Transport: coordinatorAuthTransport{headers: endpoint.Headers}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	for _, name := range []string{native.SessionToolProjectMemoryRecall, native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview} {
		if !slices.Contains(run.SessionTools.Tools, name) || slices.Contains(names, name) {
			t.Fatalf("project tool not transferred: %s", name)
		}
	}
	if !slices.Contains(names, "project_thread_dispatch__v1") {
		t.Fatal("dispatch was removed")
	}
}
