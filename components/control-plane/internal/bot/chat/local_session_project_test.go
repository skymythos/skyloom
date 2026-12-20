package workspaceagent_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProjectSessionGrantFollowsDiscoveryAndLivePolicy(t *testing.T) {
	f := newThreadToolFixture(t)
	policy := &mutableAgentToolPolicy{allowed: true}
	f.app.UseToolPolicy(policy)
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "coordinate", IdempotencyKey: "local-project", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := f.repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	bridge := &sessionAuthorizationBridge{}
	principals := &capabilityPrincipalResolver{principal: f.principal}
	modes, _ := workspaceagent.NewActionModeService(f.repo)
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: principals, SessionCapabilities: bridge, ProjectTools: f.app, ActionModes: modes}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
	grant, closeGrant, err := worker.LocalSessionTools(t.Context(), f.principal, run, local, native.SessionToolsProjectVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	for _, name := range []string{native.SessionToolProjectMemoryRecall, native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview} {
		if !slices.Contains(grant.Tools, name) {
			t.Fatalf("missing project tool %s: %v", name, grant.Tools)
		}
	}
	probe := bridge.tools[0]
	remote := &localCapabilityBridge{}
	worker.ConfigPtrForTest().SessionCapabilities = remote
	run.SessionTools = &grant
	_, _, closeEndpoints, err := worker.LocalCapabilities(t.Context(), f.principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeEndpoints()
	remoteNames := toolNames(remote.tools)
	for _, name := range grant.Tools {
		if slices.Contains(remoteNames, name) {
			t.Fatalf("local tool remains remote: %s", name)
		}
	}
	if !slices.Contains(remoteNames, "project_thread_dispatch__v1") {
		t.Fatal("unrelated dispatch tool removed")
	}
	worker.ConfigPtrForTest().Repository = nil // 授权探针不得回查本地会话或项目存储。
	call := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, TurnID: run.TurnID, WorkspaceID: run.WorkspaceID, Arguments: json.RawMessage(`{"toolName":"project_thread_review__v1"}`)}
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("initial authorization: %v", err)
	}
	if _, err = f.repo.UpdateWorkspaceActionMode(t.Context(), run.WorkspaceID, workspaceagent.ActionModeConfirmEach, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = probe.Execute(t.Context(), call); err == nil {
		t.Fatal("workspace policy tightening ignored")
	}
	call.Arguments = json.RawMessage(`{"toolName":"project_memory_remember__v1"}`)
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("memory semantics changed: %v", err)
	}
	policy.allowed = false
	call.Arguments = json.RawMessage(`{"toolName":"project_thread_get__v1"}`)
	if _, err = probe.Execute(t.Context(), call); err == nil {
		t.Fatal("tool policy revocation ignored")
	}
	worker.ConfigPtrForTest().Repository = repository
	if _, _, _, err = worker.LocalCapabilities(t.Context(), f.principal, run, local); err == nil {
		t.Fatal("grant survived discovery policy change")
	}
	worker.ConfigPtrForTest().Repository = nil
	principals.principal.WorkspaceIDs = nil
	call.Arguments = json.RawMessage(`{"toolName":"project_memory_recall__v1"}`)
	if _, err = probe.Execute(t.Context(), call); err == nil {
		t.Fatal("revoked workspace retained access")
	}
}

func TestGroupProjectSessionGrantExcludesPrivateTools(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	f.worker.ConfigPtrForTest().SessionCapabilities = &sessionAuthorizationBridge{}
	f.accepted.Conversation.ProjectID = "private-project"
	grant, closeGrant, err := f.worker.LocalSessionTools(ctx, f.principal, f.run, f.accepted, native.SessionToolsProjectVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	for _, name := range grant.Tools {
		if native.IsProjectSessionTool(name) {
			t.Fatalf("group received private project tool %s", name)
		}
	}
}

func TestProjectSessionGrantUsesRealMCPDirectory(t *testing.T) {
	for _, version := range []int{native.SessionToolsVersion, native.SessionToolsProjectVersion} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) { verifyProjectMCPDirectory(t, version, false) })
	}
	t.Run("v2-wrapper-without-policy", func(t *testing.T) { verifyProjectMCPDirectory(t, native.SessionToolsProjectVersion, true) })
}

type projectResolverWithoutPolicy struct {
	workspaceagent.ProjectToolResolver
}

func verifyProjectMCPDirectory(t *testing.T, version int, wrapped bool) {
	t.Helper()
	f := newThreadToolFixture(t)
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "coordinate", IdempotencyKey: "local-project-rpc", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	var registry *sessionmcp.Registry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	defer server.Close()
	registry, err = sessionmcp.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: &capabilityPrincipalResolver{principal: f.principal}, SessionCapabilities: registry, ProjectTools: f.app}})
	if wrapped {
		worker.ConfigPtrForTest().ProjectTools = projectResolverWithoutPolicy{ProjectToolResolver: f.app}
	}
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
	grant, closeGrant, err := worker.LocalSessionTools(t.Context(), f.principal, run, local, version)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	if version == native.SessionToolsProjectVersion {
		verifyProjectAuthorizationMCP(t, grant.Authorization)
	}
	run.SessionTools = &grant
	endpoints, _, closeEndpoints, err := worker.LocalCapabilities(t.Context(), f.principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeEndpoints()
	client := mcp.NewClient(&mcp.Implementation{Name: "project-local-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoints[0].URL, HTTPClient: &http.Client{Transport: coordinatorAuthTransport{headers: endpoints[0].Headers}}}, nil)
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
		local := slices.Contains(grant.Tools, name)
		remote := slices.Contains(names, name)
		expectedLocal := version == native.SessionToolsProjectVersion && (!wrapped || workspaceagent.IsLocalProjectMemoryTool(name))
		if local != expectedLocal || local == remote {
			t.Fatalf("tool %s v%d local=%t remote=%t", name, version, local, remote)
		}
	}
	if !slices.Contains(names, "project_thread_dispatch__v1") {
		t.Fatal("platform dispatch missing")
	}
}

func verifyProjectAuthorizationMCP(t *testing.T, endpoint native.MCPServer) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "project-probe-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint.URL, HTTPClient: &http.Client{Transport: coordinatorAuthTransport{headers: endpoint.Headers}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: native.SessionToolsAuthorizeToolName, Arguments: map[string]any{"toolName": native.SessionToolProjectMemoryRecall}})
	if err != nil || result.IsError {
		t.Fatalf("authorized project probe failed: %+v %v", result, err)
	}
}
