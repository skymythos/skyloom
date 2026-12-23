package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/metadata"
)

func callPreparationRPC(t *testing.T, server *Server, fixture dispatchRunnerFixture, operation string, command api.ProjectDispatchCommand) (api.Response, error) {
	t.Helper()
	command.Authority = fixture.authority
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: operation, WorkspaceID: fixture.authority.WorkspaceID, Value: encode(command)})
	if err != nil {
		return api.Response{}, err
	}
	return *response, nil
}
func claimPreparationRPC(t *testing.T, server *Server, f dispatchRunnerFixture) api.ProjectDispatchPreparation {
	t.Helper()
	response, err := callPreparationRPC(t, server, f, api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil || response.Error != "" {
		t.Fatalf("claim: %+v %v", response, err)
	}
	var claim api.ProjectDispatchPreparation
	if err = json.Unmarshal(response.Data, &claim); err != nil {
		t.Fatal(err)
	}
	return claim
}
func setPreparationLeaseExpired(t *testing.T, f dispatchRunnerFixture, work string) {
	t.Helper()
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	record, err := dispatchRecord(t.Context(), tx, f.authority, work, 1)
	if err != nil {
		t.Fatal(err)
	}
	record.LeaseUntil = time.Now().UTC().Add(-time.Second)
	if err = saveProjectDispatch(t.Context(), tx, record); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
func TestRunnerDispatchPreparationRetryApprovalAndExpiredFence(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "broker-retry")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7, executor: &dispatchTestExecutor{started: make(chan native.RunRequest, 1)}}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	first := claimPreparationRPC(t, server, f)
	if first.Kind != "thread" {
		t.Fatalf("unexpected preparation kind: %+v", first)
	}
	retry := api.ProjectDispatchPrepared{Claim: first.Claim, Disposition: "retry"}
	response, err := callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &retry})
	if err != nil || response.Error != "" {
		t.Fatalf("retry: %+v %v", response, err)
	}
	response, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &retry})
	if err != nil || response.Error != "conflict" {
		t.Fatalf("old completion after retry: %+v %v", response, err)
	}
	// Retry is a bounded outbox delay; wait for its public claim instead of modifying scheduling state.
	testConvPollUntil(t, 4*time.Second, 20*time.Millisecond, func() bool {
		response, err = callPreparationRPC(t, server, f, api.DispatchClaim, api.ProjectDispatchCommand{})
		if err != nil {
			t.Fatal(err)
		}
		if response.Error == "" {
			return true
		}
		if response.Error != "not_found" {
			t.Fatalf("retry not claimable: %+v", response)
		}
		return false
	}, func() {
		t.Fatalf("retry not claimable: %+v", response)
	})
	var second api.ProjectDispatchPreparation
	if err = json.Unmarshal(response.Data, &second); err != nil {
		t.Fatal(err)
	}
	if second.Claim.Fence <= first.Claim.Fence {
		t.Fatalf("fence did not advance: %+v %+v", first.Claim, second.Claim)
	}
	setPreparationLeaseExpired(t, f, "broker-retry")
	third := claimPreparationRPC(t, server, f)
	late := api.ProjectDispatchPrepared{Claim: second.Claim, Disposition: "allow"}
	response, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &late})
	if err != nil || response.Error != "conflict" {
		t.Fatalf("expired claim applied: %+v %v", response, err)
	}
	approval := api.ProjectDispatchPrepared{Claim: third.Claim, Disposition: "awaiting_approval"}
	response, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &approval})
	if err != nil || response.Error != "" {
		t.Fatalf("approval response: %+v %v", response, err)
	}
	var pending api.ProjectDispatchRecord
	if err = json.Unmarshal(response.Data, &pending); err != nil {
		t.Fatal(err)
	}
	if pending.Operation.Phase != "awaiting_approval" {
		t.Fatalf("approval phase: %+v", pending.Operation)
	}
	decision := &api.ProjectDispatchDecision{WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID, WorkItemID: "broker-retry", OperationRevision: 1, ExpectedRevision: pending.Operation.Revision, RequestSHA256: "wrong", Decision: "approve", RequestID: "approval"}
	response, err = callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: decision})
	if err != nil || response.Error != "conflict" {
		t.Fatalf("wrong approval digest: %+v %v", response, err)
	}
	decision.RequestSHA256 = pending.Operation.RequestSHA256
	response, err = callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: decision})
	if err != nil || response.Error != "" {
		t.Fatalf("approve: %+v %v", response, err)
	}
	local, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	blocked := claimPreparationRPC(t, server, f)
	response, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: blocked.Claim, Disposition: "blocked", FailureCode: "principal_revoked", Message: "身份已撤销"}})
	if err != nil || response.Error != "" {
		t.Fatalf("blocked: %+v %v", response, err)
	}
	var final api.ProjectDispatchRecord
	if err = json.Unmarshal(response.Data, &final); err != nil {
		t.Fatal(err)
	}
	if final.Operation.Phase != "blocked" || final.Operation.FailureCode != "principal_revoked" {
		t.Fatalf("blocked phase: %+v", final.Operation)
	}
}

func TestRunnerDispatchStoreRejectsAlteredFrozenScopeAndInput(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*api.ProjectDispatchRecord)
	}{
		{"other user", func(v *api.ProjectDispatchRecord) { v.Authority.UserID = "other" }},
		{"other workspace", func(v *api.ProjectDispatchRecord) { v.Operation.WorkspaceID = "other" }},
		{"other parent", func(v *api.ProjectDispatchRecord) { v.Operation.ParentConversationID = "other" }},
		{"objective changed", func(v *api.ProjectDispatchRecord) { v.Operation.Objective = "different" }},
		{"criteria changed", func(v *api.ProjectDispatchRecord) { v.Operation.AcceptanceCriteria = []string{"changed"} }},
		{"source turn missing", func(v *api.ProjectDispatchRecord) { v.SourceTurn = "missing" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := f.record(t, "scope-test")
			tc.mutate(&record)
			if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err == nil {
				t.Fatal("tampered registration accepted")
			}
		})
	}
	changed := f.authority
	changed.Epoch++
	_, err := f.store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchGet, WorkspaceID: changed.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: changed, WorkItemID: "scope-test", OperationRevision: 1})})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("stale scope: %v", err)
	}
	record := f.record(t, "scope-test")
	if _, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatalf("valid record: %v", err)
	}
}

type dispatchCapacityGateExecutor struct{ available atomic.Int32 }

func (e *dispatchCapacityGateExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	return errors.New("unexpected native launch")
}
func (e *dispatchCapacityGateExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}
func (e *dispatchCapacityGateExecutor) ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity {
	return api.ProjectCapacity{Known: true, Available: int(e.available.Load())}
}

func TestRunnerDispatchCapacityGatesPlatformPreparation(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "capacity")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	executor := &dispatchCapacityGateExecutor{}
	server := &Server{store: f.store, generation: 7, executor: executor}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	response, err := callPreparationRPC(t, server, f, api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil || response.Error != "not_found" {
		t.Fatalf("capacity bypassed: %+v %v", response, err)
	}
	executor.available.Store(1)
	testConvPollUntil(t, 4*time.Second, 20*time.Millisecond, func() bool {
		local, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
		if err == nil {
			return true
		}
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("capacity retry: %v", err)
		}
		return false
	}, func() {
		t.Fatalf("capacity retry: %v", err)
	})
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	claim := claimPreparationRPC(t, server, f)
	if claim.Kind != "thread" || claim.Record.Operation.ID != record.Operation.ID {
		t.Fatalf("wrong preparation: %+v", claim)
	}
}

func TestRunnerDispatchApprovalDecisionsRemainBoundToVersion(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	server := &Server{store: f.store, generation: 7}
	record := f.record(t, "approved")
	record.Operation.Phase = "awaiting_approval"
	value, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record})
	if err != nil {
		t.Fatal(err)
	}
	current := value.(api.ProjectDispatchRecord)
	decision := &api.ProjectDispatchDecision{WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID, WorkItemID: "approved", OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: current.Operation.RequestSHA256, Decision: "approve", RequestID: "decision-once"}
	first, err := callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: decision})
	if err != nil || first.Error != "" {
		t.Fatalf("approve: %+v %v", first, err)
	}
	replay, err := callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: decision})
	if err != nil || replay.Error != "" {
		t.Fatalf("approval replay: %+v %v", replay, err)
	}
	var approved, again api.ProjectDispatchRecord
	if json.Unmarshal(first.Data, &approved) != nil || json.Unmarshal(replay.Data, &again) != nil || approved.Operation.Revision != again.Operation.Revision || approved.Operation.ApprovedRevision != 1 || approved.Operation.ApprovedSHA256 != record.Operation.RequestSHA256 {
		t.Fatalf("unstable approval: %+v %+v", approved.Operation, again.Operation)
	}
	altered := *decision
	altered.Decision = "reject"
	response, err := callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: &altered})
	if err != nil || response.Error != "conflict" {
		t.Fatalf("same command altered: %+v %v", response, err)
	}
	stale := *decision
	stale.RequestID = "new-decision"
	response, err = callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: &stale})
	if err != nil || response.Error != "conflict" {
		t.Fatalf("stale approval: %+v %v", response, err)
	}
	rejected := f.record(t, "rejected")
	rejected.Operation.Phase = "awaiting_approval"
	value, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &rejected})
	if err != nil {
		t.Fatal(err)
	}
	current = value.(api.ProjectDispatchRecord)
	reject := &api.ProjectDispatchDecision{WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID, WorkItemID: "rejected", OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: current.Operation.RequestSHA256, Decision: "reject"}
	response, err = callPreparationRPC(t, server, f, api.DispatchDecide, api.ProjectDispatchCommand{Decision: reject})
	if err != nil || response.Error != "" {
		t.Fatalf("reject: %+v %v", response, err)
	}
	var result api.ProjectDispatchRecord
	if json.Unmarshal(response.Data, &result) != nil || result.Operation.Phase != "rejected" {
		t.Fatalf("reject result: %s", response.Data)
	}
	reject.ExpectedRevision = result.Operation.Revision
	reject.RequestID = "cancel-terminal"
	response, err = callPreparationRPC(t, server, f, api.DispatchCancel, api.ProjectDispatchCommand{Decision: reject})
	if err != nil || response.Error != "" {
		t.Fatalf("cancel terminal: %+v %v", response, err)
	}
}

func TestRunnerDispatchMCPRegistrationRetriesFailedPlatformPreparation(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "prepare-retry")
	record.SourceMessageID = f.source.MessageID
	var attempts atomic.Int32
	provider := mcp.NewServer(&mcp.Implementation{Name: "preparation-failure", Version: "1"}, nil)
	provider.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": true}}, nil
	})
	provider.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if attempts.Add(1) == 1 {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "temporarily unavailable"}}}, nil
		}
		return &mcp.CallToolResult{StructuredContent: record}, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return provider }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer endpoint.Close()
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: endpoint.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	args := map[string]any{"workItemId": "prepare-retry", "operationRevision": 1, "objective": "实现任务", "acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex"}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
	if _, err = f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "prepare-retry", OperationRevision: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed prepare wrote intent: %v", err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	if attempts.Load() != 2 {
		t.Fatalf("expected one safe retry, got %d", attempts.Load())
	}
}
