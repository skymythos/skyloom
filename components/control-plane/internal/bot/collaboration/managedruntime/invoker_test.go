package managedruntime

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type workspaceStub struct{ binding WorkspaceBinding }

func (s workspaceStub) ResolveConversationWorkspace(_ context.Context, principal identity.Principal, workspaceID, conversationID string) (WorkspaceBinding, error) {
	if !principal.CanAccessWorkspace(workspaceID) || s.binding.ConversationID != conversationID {
		return WorkspaceBinding{}, errors.New("forbidden")
	}
	return s.binding, nil
}

type executionStub struct {
	started StartRequest
	value   Execution
	gets    int
	err     error
	cancels int
	// targets 记录每次 Get/Cancel/Reconcile 收到的原目标，证明调用链没有丢失或替换它。
	targets []*collaboration.ExecutionTarget
}

func (s *executionStub) Reconcile(_ context.Context, _ identity.Principal, workspaceID, conversationID, id string, target *collaboration.ExecutionTarget) (State, error) {
	s.targets = append(s.targets, target)
	if id != s.value.ID || workspaceID != "workspace-a" || conversationID != "conversation-a" {
		return "", errors.New("not found")
	}
	return s.value.State, s.err
}

func (s *executionStub) Cancel(_ context.Context, _ identity.Principal, workspaceID, conversationID, id string, target *collaboration.ExecutionTarget) error {
	s.targets = append(s.targets, target)
	if id != s.value.ID || workspaceID != "workspace-a" || conversationID != "conversation-a" {
		return errors.New("not found")
	}
	s.cancels++
	return s.err
}

func (s *executionStub) Start(_ context.Context, _ identity.Principal, request StartRequest) (Execution, error) {
	s.started = request
	return s.value, s.err
}
func (s *executionStub) Get(_ context.Context, _ identity.Principal, workspaceID, conversationID, id string, target *collaboration.ExecutionTarget) (Execution, error) {
	s.gets++
	s.targets = append(s.targets, target)
	if id != s.value.ID || workspaceID != "workspace-a" || conversationID != "conversation-a" {
		return Execution{}, errors.New("not found")
	}
	return s.value, s.err
}

func TestInvokeStartsOneDurableManagedExecutionInConversationWorkspace(t *testing.T) {
	port := &executionStub{value: Execution{ID: "managed-1", State: StateWorking}}
	invoker, err := New(Config{
		Workspaces: workspaceStub{binding: WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Path: "/workspace/sessions/workspace-a/conversation-a", EnvironmentGeneration: 7}},
		Executions: port,
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	lock := managedLock()
	lock.AssetID = "stable-hub-agent"
	lock.ManagedRole.MCPToolPolicies = map[string]map[string]string{"mcp/issues@2.0.0": {"write": "ask"}}
	output, err := invoker.Invoke(t.Context(), principal, lock, collaboration.InvokeInput{InvocationID: "invoke-a", ConversationID: "conversation-a", SessionID: "session-a", TurnID: "turn-a", Instruction: "Review the current work", Memory: &collaboration.FrozenMemory{Text: "Prefer concise evidence"}})
	if err != nil || output.Status != collaboration.SessionWorking || output.ExecutionID != "managed-1" || output.Text != "" {
		t.Fatalf("Invoke() = %#v, %v", output, err)
	}
	if port.started.Definition.AgentID != "stable-hub-agent" || port.started.Workspace.Path != "/workspace/sessions/workspace-a/conversation-a" || port.started.Workspace.EnvironmentGeneration != 7 || port.started.Definition.RolePrompt != "Act as a reviewer." || len(port.started.Definition.Capabilities) != 2 {
		t.Fatalf("Start() request = %#v", port.started)
	}
	lock.ManagedRole.MCPToolPolicies["mcp/issues@2.0.0"]["write"] = "allow"
	if got := port.started.Definition.MCPToolPolicies["mcp/issues@2.0.0"]["write"]; got != "ask" {
		t.Fatalf("Start() did not freeze tool policy: %q", got)
	}

}

func TestPollUsesPersistedExecutionIdentityAndNeverStartsAgain(t *testing.T) {
	port := &executionStub{value: Execution{ID: "managed-1", State: StateCompleted, Text: "No blocking issue."}}
	invoker, _ := New(Config{Workspaces: workspaceStub{}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	output, err := invoker.Poll(t.Context(), principal, managedLock(), collaboration.InvokeInput{ConversationID: "conversation-a", ExecutionID: "managed-1"})
	if err != nil || output.Status != collaboration.SessionReady || output.Text != "No blocking issue." || port.gets != 1 || port.started.InvocationID != "" {
		t.Fatalf("Poll() = %#v, gets=%d started=%#v err=%v", output, port.gets, port.started, err)
	}
}

func TestInvokeRejectsA2AAndFloatingCapabilities(t *testing.T) {
	port := &executionStub{value: Execution{ID: "managed-1", State: StateWorking}}
	invoker, _ := New(Config{Workspaces: workspaceStub{}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if _, err := invoker.Invoke(t.Context(), principal, collaboration.AgentLock{ExecutionKind: assetlibrary.AgentExecutionA2A, WorkspaceID: "workspace-a"}, collaboration.InvokeInput{InvocationID: "i", Instruction: "x"}); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("A2A Invoke() error = %v", err)
	}
	lock := managedLock()
	lock.ManagedRole.CapabilityRefs[0].Version = "latest"
	if _, err := invoker.Invoke(t.Context(), principal, lock, collaboration.InvokeInput{InvocationID: "i", Instruction: "x"}); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("floating Invoke() error = %v", err)
	}
}

func TestTransportUnavailableRemainsRetryableForStartAndPoll(t *testing.T) {
	port := &executionStub{value: Execution{ID: "managed-1"}, err: ErrUnavailable}
	invoker, _ := New(Config{Workspaces: workspaceStub{binding: WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Path: "/workspace", EnvironmentGeneration: 1}}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if _, err := invoker.Invoke(t.Context(), principal, managedLock(), collaboration.InvokeInput{InvocationID: "invoke", ConversationID: "conversation-a", SessionID: "session", TurnID: "turn", Instruction: "Review"}); !errors.Is(err, collaboration.ErrExecutionUnavailable) {
		t.Fatalf("start unavailable = %v", err)
	}
	if _, err := invoker.Poll(t.Context(), principal, managedLock(), collaboration.InvokeInput{ConversationID: "conversation-a", ExecutionID: "managed-1"}); !errors.Is(err, collaboration.ErrExecutionUnavailable) {
		t.Fatalf("poll unavailable = %v", err)
	}
}

func TestInvokePreservesPersonalCredentialRequirement(t *testing.T) {
	port := &executionStub{err: collaboration.ErrPersonalCredentialRequired}
	invoker, _ := New(Config{Workspaces: workspaceStub{binding: WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Path: "/workspace", EnvironmentGeneration: 1}}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	_, err := invoker.Invoke(t.Context(), principal, managedLock(), collaboration.InvokeInput{InvocationID: "invoke", ConversationID: "conversation-a", SessionID: "session", TurnID: "turn", Instruction: "Review"})
	if !errors.Is(err, collaboration.ErrPersonalCredentialRequired) {
		t.Fatalf("configuration requirement hidden: %v", err)
	}
}

func TestCancelUsesPersistedManagedExecutionIdentity(t *testing.T) {
	port := &executionStub{value: Execution{ID: "managed-1", State: StateWorking}}
	invoker, _ := New(Config{Workspaces: workspaceStub{}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	err := invoker.Cancel(t.Context(), principal, managedLock(), collaboration.InvokeInput{ConversationID: "conversation-a", ExecutionID: "managed-1"})
	if err != nil || port.cancels != 1 {
		t.Fatalf("cancel calls=%d err=%v", port.cancels, err)
	}
}

func managedLock() collaboration.AgentLock {
	return collaboration.AgentLock{
		ExecutionKind: assetlibrary.AgentExecutionManagedRole,
		WorkspaceID:   "workspace-a", ReleaseID: "release-a", ReleaseDigest: "sha256:release",
		ManagedRole: &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "reviewer", Description: "Reviews work", Version: "1.0.0", Instructions: "Act as a reviewer.", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{
			{Kind: "skill", Name: "review", Version: "1.2.0", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{Kind: "mcp", Name: "issues", Version: "2.0.0", Digest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		}},
	}
}

func TestDefinitionSeparatesEmployeeIdentityFromRoleMemory(t *testing.T) {
	for _, source := range []string{"", "temporary", "employee"} {
		t.Run(source, func(t *testing.T) {
			lock := managedLock()
			lock.AssetID, lock.IdentitySource = "stable-identity", source
			definition, err := definitionFromLock(lock)
			if err != nil {
				t.Fatal(err)
			}
			wantAgent, wantMemory := "stable-identity", "stable-identity"
			switch source {
			case "temporary":
				wantAgent, wantMemory = "", ""
			case "employee":
				wantMemory = ""
			}
			if definition.AgentID != wantAgent || definition.RoleMemoryAgentID() != wantMemory {
				t.Fatalf("execution identity=%q memory identity=%q", definition.AgentID, definition.RoleMemoryAgentID())
			}
		})
	}
}

func TestTemporaryDefinitionHasNoLearningIdentity(t *testing.T) {
	lock := managedLock()
	lock.AssetID = "must-not-inherit"
	lock.IdentitySource = "temporary"
	definition, err := definitionFromLock(lock)
	if err != nil || definition.AgentID != "" {
		t.Fatalf("temporary learning identity = %q, %v", definition.AgentID, err)
	}
}

// 原目标必须原样贯穿 Start、Poll（Get）、Cancel 与 Reconcile：调用链不能丢失它，
// 更不能在中途用当前环境替换。
func TestExecutionTargetIsCarriedThroughStartPollCancelAndReconcile(t *testing.T) {
	target := &collaboration.ExecutionTarget{OwnerID: "user-a", EnvironmentID: "env-1", Generation: 3}
	port := &executionStub{value: Execution{ID: "managed-1", State: StateWorking}}
	invoker, _ := New(Config{Workspaces: workspaceStub{binding: WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Path: "/workspace", EnvironmentGeneration: 3}}, Executions: port})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	input := collaboration.InvokeInput{ExecutionTarget: target, InvocationID: "invoke", ConversationID: "conversation-a", SessionID: "session", TurnID: "turn", Instruction: "Review"}
	if _, err := invoker.Invoke(t.Context(), principal, managedLock(), input); err != nil {
		t.Fatal(err)
	}
	if port.started.Target != target {
		t.Fatalf("Start target = %#v", port.started.Target)
	}
	input.ExecutionID = "managed-1"
	if _, err := invoker.Poll(t.Context(), principal, managedLock(), input); err != nil {
		t.Fatal(err)
	}
	if err := invoker.Cancel(t.Context(), principal, managedLock(), input); err != nil {
		t.Fatal(err)
	}
	if state, err := invoker.Reconcile(t.Context(), principal, managedLock(), input); err != nil || state != collaboration.ReconcileRunning {
		t.Fatalf("Reconcile() = %q, %v", state, err)
	}
	if len(port.targets) != 3 {
		t.Fatalf("recorded %d targets", len(port.targets))
	}
	for i, got := range port.targets {
		if got != target {
			t.Fatalf("call %d lost the original target: %#v", i, got)
		}
	}
}

func TestReconcileReportsOnlyStateAndNeverStarts(t *testing.T) {
	principal := identity.Principal{SubjectID: "user-a"}
	for state, want := range map[State]collaboration.ReconcileState{StateWorking: collaboration.ReconcileRunning, StateInputRequired: collaboration.ReconcileRunning, StateCompleted: collaboration.ReconcileTerminal, StateFailed: collaboration.ReconcileTerminal} {
		port := &executionStub{value: Execution{ID: "managed-1", State: state, Text: "must never be returned"}}
		invoker, _ := New(Config{Workspaces: workspaceStub{}, Executions: port})
		got, err := invoker.Reconcile(t.Context(), principal, managedLock(), collaboration.InvokeInput{ExecutionID: "managed-1", ConversationID: "conversation-a"})
		if err != nil || got != want || port.started.InvocationID != "" {
			t.Fatalf("state %s => %q, %v (started=%#v)", state, got, err, port.started)
		}
	}
	port := &executionStub{value: Execution{ID: "managed-1"}, err: ErrUnavailable}
	invoker, _ := New(Config{Workspaces: workspaceStub{}, Executions: port})
	if _, err := invoker.Reconcile(t.Context(), principal, managedLock(), collaboration.InvokeInput{ExecutionID: "managed-1", ConversationID: "conversation-a"}); !errors.Is(err, collaboration.ErrExecutionUnavailable) {
		t.Fatalf("unavailable original target must stay unknown: %v", err)
	}
}

func TestTwoOwnersMaterializeDifferentCapabilitiesFromTheSameRelease(t *testing.T) {
	lock := managedLock()
	optional := false
	for i := range lock.ManagedRole.CapabilityRefs {
		lock.ManagedRole.CapabilityRefs[i].Required = &optional
	}
	skill := lock.ManagedRole.CapabilityRefs[0]
	mcp := lock.ManagedRole.CapabilityRefs[1]
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	workspace := workspaceStub{binding: WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Path: "/workspace", EnvironmentGeneration: 3}}
	start := func(allowance *collaboration.CapabilityAllowance) (StartRequest, error) {
		port := &executionStub{value: Execution{ID: "managed-1", State: StateWorking}}
		invoker, err := New(Config{Workspaces: workspace, Executions: port})
		if err != nil {
			return StartRequest{}, err
		}
		_, err = invoker.Invoke(t.Context(), principal, lock, collaboration.InvokeInput{InvocationID: "invoke", ConversationID: "conversation-a", SessionID: "session", TurnID: "turn", Instruction: "Review", CapabilityAllowance: allowance, CapabilitySnapshotDigest: allowance.SnapshotDigest})
		return port.started, err
	}
	alice := allowanceOf(skill)
	alice.ConnectorAuthorized = false
	started, err := start(alice)
	if err != nil || len(started.Definition.Capabilities) != 1 || started.Definition.Capabilities[0] != skill {
		t.Fatalf("alice capabilities = %+v %v", started.Definition.Capabilities, err)
	}
	bob := allowanceOf(mcp)
	bob.ConnectorAuthorized = true
	started, err = start(bob)
	if err != nil || len(started.Definition.Capabilities) != 1 || started.Definition.Capabilities[0] != mcp {
		t.Fatalf("bob capabilities = %+v %v", started.Definition.Capabilities, err)
	}
	public := allowanceOf(mcp)
	if _, err = start(public); err != nil {
		t.Fatalf("public MCP rejected before metadata preparation: %v", err)
	}
	foreign := allowanceOf(assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: "other", Version: "1.0.0", Digest: "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"})
	if _, err = start(foreign); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("capability outside the release = %v", err)
	}
}

func allowanceOf(refs ...assetlibrary.ManagedCapabilityReference) *collaboration.CapabilityAllowance {
	return &collaboration.CapabilityAllowance{Refs: refs, SnapshotDigest: collaboration.CapabilitySnapshotDigest(refs), ProfileDigest: "profile"}
}

func TestAllowanceCannotDropLegacyRequiredCapabilities(t *testing.T) {
	lock := managedLock()
	definition, err := definitionFromLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyCapabilityAllowance(definition, allowanceOf(lock.ManagedRole.CapabilityRefs[0])); !errors.Is(err, ErrInvalid) {
		t.Fatalf("required capability was removed: %v", err)
	}
	if _, err := applyCapabilityAllowance(definition, allowanceOf(lock.ManagedRole.CapabilityRefs...)); err != nil {
		t.Fatal(err)
	}
}
