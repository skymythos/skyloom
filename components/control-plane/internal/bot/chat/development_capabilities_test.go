package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type capabilityPrincipalResolver struct{ principal iam.Principal }

func (resolver *capabilityPrincipalResolver) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return resolver.principal, nil
}

type capabilityToolResolver struct {
	tools  []agentruntime.RuntimeTool
	prompt string
}

func (resolver capabilityToolResolver) ResolveTurnTools(context.Context, iam.Principal, string, string, string) ([]agentruntime.RuntimeTool, string, error) {
	if resolver.prompt == "" {
		resolver.prompt = "Use governed collaboration tools."
	}
	return resolver.tools, resolver.prompt, nil
}

type capabilityDesignResolver struct {
	session workspaceagent.DesignRuntimeSession
}

func (resolver capabilityDesignResolver) ResolveDesignSession(context.Context, iam.Principal, string, string, string, workspaceagent.DesignSession) (workspaceagent.DesignRuntimeSession, error) {
	return resolver.session, nil
}

func TestDevelopmentSessionToolsPreserveSchemaAndRecheckAuthorization(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "coordinate", IdempotencyKey: "capabilities-1",
		PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := workspaceagent.NewDesignEventTracker(repository, running, nil)
	if err != nil {
		t.Fatal(err)
	}

	definition := agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolCommand, Name: "role_agent_delegate", Version: "v2", Description: "Delegate to an authorized RoleAgent.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["role"],"properties":{"role":{"type":"string"}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["accepted"],"properties":{"accepted":{"type":"boolean"}},"additionalProperties":false}`),
		Timeout:      750 * time.Millisecond, MaxOutputBytes: 2048,
	}
	var calls int
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		principal, ok := iam.PrincipalFromContext(ctx)
		if !ok || principal.SubjectID != "user-a" || call.TurnID != accepted.Turn.ID || call.WorkspaceID != "workspace-a" {
			return nil, errors.New("lost governed binding")
		}
		calls++
		return json.RawMessage(`{"accepted":true}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Roles: []iam.Role{iam.RoleWorkspaceMember}}
	principals := &capabilityPrincipalResolver{principal: principal}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: principals, CollaborationTools: capabilityToolResolver{tools: tools}}})

	wrapped, prompt, err := worker.SessionToolsForTest(t.Context(), principal, tracker, workspaceagent.DevelopmentToolProfile)
	if err != nil {
		t.Fatal(err)
	}
	wrapped = businessTools(t, wrapped)
	if len(wrapped) != 1 || !reflect.DeepEqual(wrapped[0].Definition(), definition) {
		t.Fatalf("wrapped definition = %#v, want %#v", wrapped, definition)
	}
	if prompt == "" || !containsAll(prompt, "locally", "governed collaboration tools") {
		t.Fatalf("prompt = %q", prompt)
	}
	invalid := agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: definition.ProviderName(), Arguments: json.RawMessage(`{"unexpected":true}`)}
	if _, err = wrapped[0].Execute(t.Context(), invalid); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || calls != 0 {
		t.Fatalf("invalid schema Execute() error = %v, calls = %d", err, calls)
	}
	call := agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: definition.ProviderName(), Arguments: json.RawMessage(`{"role":"reviewer"}`)}
	if output, err := wrapped[0].Execute(t.Context(), call); err != nil || string(output) != `{"accepted":true}` {
		t.Fatalf("Execute() = %s, %v", output, err)
	}
	principals.principal.WorkspaceIDs = nil
	if _, err = wrapped[0].Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("revoked Execute() error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("underlying calls = %d, want 1", calls)
	}
}

func TestDevelopmentSessionToolsCheckpointDesignPatchOnSharedTracker(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "rename flow", IdempotencyKey: "native-design-1",
		PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256,
		DesignSession: &workspaceagent.DesignSession{ID: "design-a", AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: repository, Lease: running, LeaseTTL: time.Minute})
	definition := agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolCommand, Name: "design_patch", Version: "v1", Description: "Apply a governed design patch.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["patch"],"properties":{"patch":{"type":"string"}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["status","assetKind","assetName"],"properties":{"status":{"type":"string"},"assetKind":{"type":"string"},"assetName":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      time.Second, MaxOutputBytes: 4096,
	}
	designTools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"status":"applied","assetKind":"flow","assetName":"delivery"}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{
		Repository: repository, Principals: &capabilityPrincipalResolver{principal: principal},
		DesignTools: capabilityDesignResolver{session: workspaceagent.DesignRuntimeSession{SkillName: "skymythos-flow-design", SkillVersion: "1.0.0", SystemPrompt: "Patch the active Flow only.", Tools: designTools}},
	}})
	wrapped, prompt, err := worker.SessionToolsForTest(t.Context(), principal, tracker, workspaceagent.DevelopmentToolProfile)
	if err != nil {
		t.Fatal(err)
	}
	wrapped = businessTools(t, wrapped)
	if len(wrapped) != 1 || !containsAll(prompt, "skymythos-flow-design@1.0.0", "Patch the active Flow only.") {
		t.Fatalf("tools/prompt = %d, %q", len(wrapped), prompt)
	}
	output, err := wrapped[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: definition.ProviderName(), Arguments: json.RawMessage(`{"patch":"rename"}`),
	})
	if err != nil || string(output) != `{"status":"applied","assetKind":"flow","assetName":"delivery"}` {
		t.Fatalf("Execute() = %s, %v", output, err)
	}
	if tracker.CurrentLeaseForTest().Turn.Revision != running.Turn.Revision+3 {
		t.Fatalf("tracker revision did not advance")
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var patchEvents int
	for _, event := range detail.Events {
		if event.Type == workspaceagent.EventDesignChangeApplied && string(event.Data) == string(output) {
			patchEvents++
		}
	}
	if patchEvents != 1 {
		t.Fatalf("design patch events = %d; events = %#v", patchEvents, detail.Events)
	}
}

func containsAll(value string, fragments ...string) bool {
	for _, fragment := range fragments {
		if !strings.Contains(value, fragment) {
			return false
		}
	}
	return true
}
