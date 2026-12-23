package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type fakeLocalConnectorBridge struct {
	status    localconnector.Status
	statusErr error
	relayErr  error
	jobErr    error
	calls     []fakeRelayCall
	jobReqs   []localconnector.ExecuteJobRequest
	handler   func(method string, params json.RawMessage) (json.RawMessage, error)
}

type fakeRelayCall struct {
	userID string
	method string
	params map[string]any
}

func (f *fakeLocalConnectorBridge) Status(_ context.Context, _ string) (localconnector.Status, error) {
	if f.statusErr != nil {
		return localconnector.Status{}, f.statusErr
	}
	return f.status, nil
}

func (f *fakeLocalConnectorBridge) RelayToolRPC(_ context.Context, userID, method string, raw json.RawMessage) (json.RawMessage, error) {
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	f.calls = append(f.calls, fakeRelayCall{userID: userID, method: method, params: parsed})
	if f.relayErr != nil {
		return nil, f.relayErr
	}
	if f.handler != nil {
		return f.handler(method, raw)
	}
	switch method {
	case "fs.read":
		return json.RawMessage(`{"content":"package loopforge\n"}`), nil
	case "fs.search":
		return json.RawMessage(`{"matches":[{"path":"go.mod","line":1}]}`), nil
	case "fs.write":
		return json.RawMessage(`{"written":true}`), nil
	case "git.status":
		return json.RawMessage(`{"output":"## main\n M README.md\n"}`), nil
	case "git.diff":
		return json.RawMessage(`{"output":"diff --git a/README.md b/README.md"}`), nil
	case "proc.exec":
		return json.RawMessage(`{"exitCode":0,"stdout":"README.md\ngo.mod\n","stderr":""}`), nil
	case "browser.action":
		return json.RawMessage(`{"action":"observe","url":"http://localhost:5173","title":"LoopForge","snapshot":"[e1] button \"Submit\""}`), nil
	default:
		return nil, errors.New("unexpected method: " + method)
	}
}

func (f *fakeLocalConnectorBridge) ExecuteJob(_ context.Context, req localconnector.ExecuteJobRequest) (localconnector.JobResult, error) {
	f.jobReqs = append(f.jobReqs, req)
	if f.jobErr != nil {
		return localconnector.JobResult{}, f.jobErr
	}
	if f.relayErr != nil {
		return localconnector.JobResult{}, f.relayErr
	}
	return localconnector.JobResult{JobID: "job-1", ExitCode: 0, Stdout: "README.md\ngo.mod\n", Stderr: ""}, nil
}

func testCompanionStatus() localconnector.Status {
	return localconnector.Status{
		EnvironmentTier: localconnector.TierCompanion,
		State:           localconnector.StateOnline,
		Online:          true,
		DeviceName:      "MacBook-Pro",
		OS:              "darwin",
		Arch:            "arm64",
		DispatchedDirectories: []localconnector.DispatchedDirectory{
			{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge", Branch: "main"},
			{ID: "ws-docs", Path: "/Users/alice/Documents/notes", Label: "notes"},
		},
	}
}

func newLocalConnectorWorkerFixture(t *testing.T, lc *fakeLocalConnectorBridge, runtimeID string) (*workspaceagent.Worker, iam.Principal, native.RunRequest, api.Accept, *localCapabilityBridge) {
	t.Helper()
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", RuntimeID: runtimeID, Text: "inspect repo",
		IdempotencyKey: "lc-" + runtimeID, PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	bridge := &localCapabilityBridge{}
	events := &localEventRepository{Repository: repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{
		Repository:          events,
		Principals:          &capabilityPrincipalResolver{principal: principal},
		SessionCapabilities: bridge,
		LocalConnector:      lc,
	}})
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, RuntimeID: runtimeID}
	return worker, principal, run, local, bridge
}

func TestLocalConnectorToolsTierAndPromptAwareness(t *testing.T) {
	lc := &fakeLocalConnectorBridge{status: testCompanionStatus()}
	worker, principal, run, local, bridge := newLocalConnectorWorkerFixture(t, lc, "pi")

	servers, prompt, closeFn, err := worker.LocalCapabilities(t.Context(), principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	if len(servers) != 2 || servers[0].Name != "skymythos-platform" || servers[1].Name != "skymythos-platform-interaction" {
		t.Fatalf("expected skymythos-platform + skymythos-platform-interaction servers, got %+v", servers)
	}
	if !slices.Contains(toolNames(bridge.opened[0]), "local_connector_exec__v1") || slices.Contains(toolNames(bridge.opened[1]), "local_connector_exec__v1") {
		t.Fatalf("local_connector_exec__v1 must be mounted on skymythos-platform-interaction only: opened0=%v opened1=%v", toolNames(bridge.opened[0]), toolNames(bridge.opened[1]))
	}

	names := toolNames(bridge.tools)
	for _, want := range []string{
		"local_connector_workspaces__v1", "local_connector_list_files__v1", "local_connector_read_file__v1",
		"local_connector_search_text__v1", "local_connector_git_status__v1", "local_connector_git_diff__v1",
		"local_connector_write_file__v1", "local_connector_exec__v1", "local_connector_browser__v1",
	} {
		if !slices.Contains(names, want) {
			t.Fatalf("missing local-connector tool %s in %v", want, names)
		}
	}
	if slices.Contains(names, "local_connector_desktop__v1") || strings.Contains(prompt, "local_connector_desktop") {
		t.Fatalf("removed desktop tool still exposed: names=%v prompt=%s", names, prompt)
	}
	if !strings.Contains(prompt, "id=ws-loop path=/Users/alice/Github/LoopForge branch=main") ||
		!strings.Contains(prompt, "mcp_skymythos-platform_local_connector_read_file__v1") ||
		!strings.Contains(prompt, "mcp_skymythos-platform-interaction_local_connector_exec__v1") {
		t.Fatalf("unexpected companion prompt: %s", prompt)
	}
	execDef := localTool(bridge.tools, "local_connector_exec__v1").Definition()
	if execDef.Timeout != time.Hour || execDef.Interaction != agentruntime.RuntimeInteractionDurableJob {
		t.Fatalf("local_connector_exec definition = %+v, want 1h durable_job", execDef)
	}

	// Switch to workstation tier: no local-connector tools should be exposed.
	lc.status.EnvironmentTier = localconnector.TierWorkstation
	bridge.tools = nil
	_, wsPrompt, closeWS, err := worker.LocalCapabilities(t.Context(), principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWS()
	if slices.Contains(toolNames(bridge.tools), "local_connector_read_file__v1") || strings.Contains(wsPrompt, "local-connector") {
		t.Fatalf("workstation leaked local-connector tools: tools=%v prompt=%s", toolNames(bridge.tools), wsPrompt)
	}
}

func TestLocalConnectorToolsDefaultBindingAbsPathStripAndSecurity(t *testing.T) {
	lc := &fakeLocalConnectorBridge{status: testCompanionStatus()}
	worker, principal, run, local, bridge := newLocalConnectorWorkerFixture(t, lc, "codex")
	local.Conversation.LocalDirectories = []api.LocalDirectoryBinding{{ID: "ws-docs", Path: "/Users/alice/Documents/notes", Label: "notes"}}

	_, _, closeFn, err := worker.LocalCapabilities(t.Context(), principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	// Omitting workspaceId uses explicitly bound local directory first ("ws-docs").
	if _, err = localTool(bridge.tools, "local_connector_read_file__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "local_connector_read_file__v1",
		Arguments: json.RawMessage(`{"path":"todo.md"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if lc.calls[0].params["workspaceId"] != "ws-docs" || lc.calls[0].params["path"] != "todo.md" {
		t.Fatalf("unexpected bound call: %+v", lc.calls[0])
	}

	// Passing an authorized absolute path strips prefix automatically and picks matching directoryId.
	if _, err = localTool(bridge.tools, "local_connector_read_file__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "local_connector_read_file__v1",
		Arguments: json.RawMessage(`{"path":"/Users/alice/Github/LoopForge/cmd/main.go"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if lc.calls[1].params["workspaceId"] != "ws-loop" || lc.calls[1].params["path"] != "cmd/main.go" {
		t.Fatalf("abs path strip failed: %+v", lc.calls[1])
	}

	// Path traversal with .. must be rejected with ErrRuntimeToolLocalConnectorRejected.
	if _, err = localTool(bridge.tools, "local_connector_read_file__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "local_connector_read_file__v1",
		Arguments: json.RawMessage(`{"path":"../.ssh/id_rsa"}`),
	}); !errors.Is(err, agentruntime.ErrRuntimeToolLocalConnectorRejected) {
		t.Fatalf("expected traversal ErrRuntimeToolLocalConnectorRejected, got %v", err)
	}

	// Queries/git/write/exec succeed in non-plan mode.
	for _, tc := range []struct {
		name string
		args string
		want string
	}{
		{"local_connector_workspaces__v1", `{}`, ""},
		{"local_connector_list_files__v1", `{"path":"."}`, "proc.exec"},
		{"local_connector_search_text__v1", `{"query":"LoopForge","maxMatches":5}`, "fs.search"},
		{"local_connector_git_status__v1", `{"directoryId":"LoopForge"}`, "git.status"},
		{"local_connector_git_diff__v1", `{"directoryId":"ws-loop"}`, "git.diff"},
		{"local_connector_write_file__v1", `{"path":"out.txt","content":"hi"}`, "fs.write"},
	} {
		out, callErr := localTool(bridge.tools, tc.name).Execute(t.Context(), agentruntime.RuntimeToolCall{
			WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: tc.name, Arguments: json.RawMessage(tc.args),
		})
		if callErr != nil || len(out) == 0 {
			t.Fatalf("%s failed: out=%s err=%v", tc.name, out, callErr)
		}
		if tc.want != "" && lc.calls[len(lc.calls)-1].method != tc.want {
			t.Fatalf("%s routed method=%s want=%s", tc.name, lc.calls[len(lc.calls)-1].method, tc.want)
		}
	}
	execOut, execErr := localTool(bridge.tools, "local_connector_exec__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, SourceCallID: "call-exec-1",
		Name: "local_connector_exec__v1", Arguments: json.RawMessage(`{"command":"go","args":["version"]}`),
	})
	if execErr != nil || len(execOut) == 0 || len(lc.jobReqs) != 1 || lc.jobReqs[0].SourceCallID != "call-exec-1" || lc.jobReqs[0].TurnID != run.TurnID {
		t.Fatalf("local_connector_exec__v1 = (%s, %v), jobReqs=%+v", execOut, execErr, lc.jobReqs)
	}
	lc.jobErr = localconnector.ErrUnsupportedMethod
	if _, err := localTool(bridge.tools, "local_connector_exec__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, SourceCallID: "call-exec-unsupported",
		Name: "local_connector_exec__v1", Arguments: json.RawMessage(`{"command":"go","args":["version"]}`),
	}); !errors.Is(err, agentruntime.ErrRuntimeToolLocalConnectorUnavailable) {
		t.Fatalf("expected ErrRuntimeToolLocalConnectorUnavailable on unsupported method, got %v", err)
	}
}

func TestLocalConnectorPlanModeCoordinatorAndOfflineGuards(t *testing.T) {
	lc := &fakeLocalConnectorBridge{status: testCompanionStatus()}
	f := newThreadToolFixture(t)
	f.repo.project.LocalDirectories = []api.LocalDirectoryBinding{{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}}
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main",
		ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", WorkMode: workspaceagent.WorkModePlan, Text: "plan",
		IdempotencyKey: "lc-coord", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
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
	_ = workspaceagent.ConvertLocal(accepted, &local)
	bridge := &localCapabilityBridge{}
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{
		Repository: repository, Principals: &capabilityPrincipalResolver{principal: f.principal},
		SessionCapabilities: bridge, ProjectTools: f.app, LocalConnector: lc,
	}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
	_, prompt, closeFn, err := worker.LocalCapabilities(t.Context(), f.principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	names := toolNames(bridge.tools)
	if slices.Contains(names, "local_connector_write_file__v1") || slices.Contains(names, "local_connector_exec__v1") {
		t.Fatalf("coordinator must filter write/exec tools: %v", names)
	}
	if !slices.Contains(names, "local_connector_read_file__v1") || !strings.Contains(prompt, "ws-loop") {
		t.Fatalf("coordinator missing readonly local-connector tools/prompt: names=%v", names)
	}

	// Verify WorkModePlan rejects write/exec on direct tool invocation and offline error message works.
	planTurn := workspaceagent.Turn{ID: "turn-plan", WorkspaceID: "workspace-a", WorkMode: workspaceagent.WorkModePlan}
	lcCtx := workspaceagent.LocalConnectorTurnContextForTest(workspaceagent.TestLocalConnectorTurnContext{Companion: true, Status: lc.status})
	if _, err = worker.ExecLocalWriteFileForTest(t.Context(), "user-a", planTurn, lc.status, lcCtx, json.RawMessage(`{"path":"a.go","content":"x"}`)); err == nil || !strings.Contains(err.Error(), "只读") {
		t.Fatalf("expected plan read-only error on write, got %v", err)
	}
	if _, err = worker.ExecLocalCommandForTest(t.Context(), "user-a", planTurn, lc.status, lcCtx, agentruntime.RuntimeToolCall{Name: "local_connector_exec__v1", Arguments: json.RawMessage(`{"command":"go","args":["test"]}`)}); err == nil || !strings.Contains(err.Error(), "只读") {
		t.Fatalf("expected plan read-only error on exec, got %v", err)
	}
	lc.status.State = localconnector.StateOffline
	lc.status.Online = false
	if _, err = worker.ExecuteLocalConnectorToolForTest(t.Context(), f.principal, workspaceagent.Turn{ID: "turn-plan", WorkspaceID: "workspace-a"}, lcCtx, agentruntime.RuntimeToolCall{Name: "local_connector_read_file__v1", Arguments: json.RawMessage(`{"path":"a.go"}`)}); err == nil || !strings.Contains(err.Error(), "离线") {
		t.Fatalf("expected offline error, got %v", err)
	}
	// Paired-but-offline local_connector_exec__v1 routes into durable ExecuteJob (waiting_online), whereas unpaired rejects immediately.
	if _, err = worker.ExecuteLocalConnectorToolForTest(t.Context(), f.principal, workspaceagent.Turn{ID: "turn-exec", WorkspaceID: "workspace-a"}, lcCtx, agentruntime.RuntimeToolCall{Name: "local_connector_exec__v1", Arguments: json.RawMessage(`{"command":"go","args":["test"]}`)}); err != nil || len(lc.jobReqs) != 1 {
		t.Fatalf("offline paired local_connector_exec__v1 = %v, jobReqs=%+v", err, lc.jobReqs)
	}
	lc.status.State = localconnector.StateUnpaired
	if _, err = worker.ExecuteLocalConnectorToolForTest(t.Context(), f.principal, workspaceagent.Turn{ID: "turn-exec", WorkspaceID: "workspace-a"}, lcCtx, agentruntime.RuntimeToolCall{Name: "local_connector_exec__v1", Arguments: json.RawMessage(`{"command":"go","args":["test"]}`)}); err == nil || !strings.Contains(err.Error(), "未配对") {
		t.Fatalf("expected unpaired error for exec, got %v", err)
	}

	// Verify developmentLocalConnectorTools path constructs run context when AgentSessions is nil/present.
	lc.status.State = localconnector.StateOnline
	lc.status.Online = true
	devTools, devPrompt := worker.DevelopmentLocalConnectorToolsForTest(t.Context(), f.principal, workspaceagent.Turn{ID: accepted.Turn.ID, WorkspaceID: "workspace-a", ConversationID: "main"})
	if len(devTools) == 0 || !strings.Contains(devPrompt, "LoopForge") {
		t.Fatalf("developmentLocalConnectorTools failed: tools=%d prompt=%s", len(devTools), devPrompt)
	}
}

func TestApplicationPrepareConversationAndProjectLocalDirectories(t *testing.T) {
	app, _, _, principal := preparationFixture(t, false)
	(*app.AgentSessionsPtrForTest()) = workspaceagent.BuiltinAgentSessionResolver{}
	lc := &fakeLocalConnectorBridge{status: testCompanionStatus()}
	if err := app.SetLocalConnector(lc); err != nil {
		t.Fatal(err)
	}

	bound := []api.LocalDirectoryBinding{{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge/", Label: "ignored"}}
	detail, err := app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID: "workspace-a", IdempotencyKey: "lc-prep-1", LocalDirectories: bound,
	})
	if err != nil || len(detail.Conversation.LocalDirectories) != 1 || detail.Conversation.LocalDirectories[0].ID != "ws-loop" || detail.Conversation.LocalDirectories[0].Branch != "main" {
		t.Fatalf("PrepareConversation localDirectories = %+v, err=%v", detail.Conversation.LocalDirectories, err)
	}
	if _, err = app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID: "workspace-a", IdempotencyKey: "lc-prep-1", LocalDirectories: []api.LocalDirectoryBinding{{ID: "ws-docs", Path: "/Users/alice/Documents/notes", Label: "notes"}},
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("expected ErrConflict on changed replay localDirectories, got %v", err)
	}
	if _, err = app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID: "workspace-a", ProjectID: "proj-1", IdempotencyKey: "lc-prep-proj", LocalDirectories: bound,
	}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected ErrInvalid when both projectId and localDirectories are set, got %v", err)
	}
	if _, err = app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID: "workspace-a", IdempotencyKey: "lc-prep-unauth", LocalDirectories: []api.LocalDirectoryBinding{{ID: "bad", Path: "/Users/alice/secret", Label: "secret"}},
	}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on unauthorized path, got %v", err)
	}

	lc.status.EnvironmentTier = localconnector.TierWorkstation
	if _, err = app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID: "workspace-a", IdempotencyKey: "lc-prep-ws", LocalDirectories: bound,
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("expected ErrConflict in workstation tier, got %v", err)
	}
	lc.status.EnvironmentTier = localconnector.TierCompanion

	authority := app.TurnsForTest().RepositoryForTest().(*projectAssociationAuthority)
	authority.response = map[string]json.RawMessage{"project.create": json.RawMessage(`{"id":"project-a"}`), "project.update": json.RawMessage(`{"id":"project-a"}`)}
	createPayload, _ := json.Marshal(api.Project{ID: "project-a", WorkspaceID: "workspace-a", Name: "L", Kind: "project", LocalDirectories: bound})
	if _, err = app.ProjectOperation(t.Context(), principal, api.Request{
		Operation: "project.create", WorkspaceID: "workspace-a", ProjectID: "project-a", IdempotencyKey: "p-create", Value: createPayload,
	}); err != nil {
		t.Fatalf("project.create failed: %v", err)
	}
	updateBadPayload, _ := json.Marshal(map[string]any{"id": "project-a", "workspaceId": "workspace-a", "name": "L", "localDirectories": []api.LocalDirectoryBinding{{ID: "bad", Path: "/Users/alice/secret", Label: "secret"}}})
	if _, err = app.ProjectOperation(t.Context(), principal, api.Request{
		Operation: "project.update", WorkspaceID: "workspace-a", ProjectID: "project-a", ExpectedRevision: 1, IdempotencyKey: "p-upd-bad", Value: updateBadPayload,
	}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on invalid project.update localDirectories, got %v", err)
	}
	updateClearPayload, _ := json.Marshal(map[string]any{"id": "project-a", "workspaceId": "workspace-a", "name": "L", "localDirectories": []api.LocalDirectoryBinding{}})
	if _, err = app.ProjectOperation(t.Context(), principal, api.Request{
		Operation: "project.update", WorkspaceID: "workspace-a", ProjectID: "project-a", ExpectedRevision: 1, IdempotencyKey: "p-upd-clear", Value: updateClearPayload,
	}); err != nil {
		t.Fatalf("project.update clear failed: %v", err)
	}
}

func TestLocalConnectorBrowserToolExecutionAndPlanGuard(t *testing.T) {
	lc := &fakeLocalConnectorBridge{status: testCompanionStatus()}
	worker, principal, run, local, bridge := newLocalConnectorWorkerFixture(t, lc, "codex")
	local.Turn.WorkMode = string(workspaceagent.WorkModePlan)
	_, _, closePlan, err := worker.LocalCapabilities(t.Context(), principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closePlan()

	browserTool := localTool(bridge.tools, "local_connector_browser__v1")
	out, err := browserTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: "local_connector_browser__v1", TurnID: run.TurnID, WorkspaceID: run.WorkspaceID,
		Arguments: json.RawMessage(`{"action":"tabs"}`),
	})
	if err != nil {
		t.Fatalf("tabs in plan mode = (%s, %v)", out, err)
	}
	out, err = browserTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: "local_connector_browser__v1", TurnID: run.TurnID, WorkspaceID: run.WorkspaceID,
		Arguments: json.RawMessage(`{"action":"observe"}`),
	})
	if err != nil || !strings.Contains(string(out), "[e1]") {
		t.Fatalf("observe in plan mode = (%s, %v)", out, err)
	}
	if _, err := browserTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: "local_connector_browser__v1", TurnID: run.TurnID, WorkspaceID: run.WorkspaceID,
		Arguments: json.RawMessage(`{"action":"click","ref":"e1"}`),
	}); !errors.Is(err, agentruntime.ErrRuntimeToolLocalConnectorRejected) {
		t.Fatalf("expected ErrRuntimeToolLocalConnectorRejected for plan mode browser click, got %v", err)
	}

	lc.status.State = localconnector.StateOffline
	lc.status.Online = false
	if _, err := localTool(bridge.tools, "local_connector_read_file__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: "local_connector_read_file__v1", TurnID: run.TurnID, WorkspaceID: run.WorkspaceID,
		Arguments: json.RawMessage(`{"path":"go.mod"}`),
	}); !errors.Is(err, agentruntime.ErrRuntimeToolLocalConnectorUnavailable) {
		t.Fatalf("expected ErrRuntimeToolLocalConnectorUnavailable when offline, got %v", err)
	}
}
