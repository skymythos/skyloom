package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	task "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	policy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	port "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	queue "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type composerRunner struct {
	port.Client
	state    queue.SessionQueue
	commands []port.ApplyCommandRequest
	err      error
	reads    []port.SessionComposerRequest
}

func (r *composerRunner) ReadSessionComposer(_ context.Context, q port.SessionComposerRequest) (json.RawMessage, error) {
	r.reads = append(r.reads, q)
	if r.err != nil {
		return nil, r.err
	}
	if q.Kind == "configuration" {
		return json.RawMessage(`{"thinking":{"configId":"effort"}}`), nil
	}
	body, _ := json.Marshal(r.state)
	return body, nil
}
func (r *composerRunner) ApplyCommand(_ context.Context, q port.ApplyCommandRequest) (port.Execution, error) {
	r.commands = append(r.commands, q)
	switch c := q.Command.(type) {
	case port.SessionModelMessageCommand:
		r.state.Items = append(r.state.Items, queue.SessionQueueItem{ID: c.MessageID, Text: c.Message, Model: c.ModelSelectionJSON, Status: "queued", Revision: 1})
	case port.SessionQueueCommand:
		var control queue.SessionQueueControl
		_ = json.Unmarshal(c.ControlJSON, &control)
		r.state.Paused = control.Action == "pause"
	}
	r.state.Revision++
	return port.Execution{}, nil
}

type composerResolver struct {
	calls int
	err   error
}

func (r *composerResolver) ResolveSessionComposer(_ context.Context, _ iam.Principal, _, _ string, _ *native.ComposerSelection) (native.ComposerRuntime, error) {
	r.calls++
	return native.ComposerRuntime{Instructions: "private instruction", MCPServers: []native.MCPServer{{Name: "mcp", URL: "https://mcp.example", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "owner-secret"}}}}}, r.err
}

type memberResolver struct{ calls int }

func (r *memberResolver) OpenSessionMembers(_ context.Context, _ iam.Principal, _ task.SessionComposerMessage, _ task.ModelSelection) (*native.MCPServer, error) {
	r.calls++
	return &native.MCPServer{Name: "members", URL: "https://members.example"}, nil
}
func composerManagerFixture(t *testing.T) (*Manager, *composerRunner, iam.Principal, persistedRecord) {
	t.Helper()
	record := validV1PersistedRecord()
	record.Model.Protocol = "openai-responses"
	runner := &composerRunner{state: queue.SessionQueue{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", Items: []queue.SessionQueueItem{}}}
	runner.state.Revision = 1
	resolved := gateway.ResolvedModel{GatewayID: record.Model.GatewayID, GatewayRevision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, ProviderID: record.Model.ProviderID, Model: record.Model.Profile, ModelID: record.Model.ModelID, Protocol: queue.ModelProtocolOpenAIResponses, SupportedProtocols: []queue.ModelProtocol{queue.ModelProtocolOpenAIResponses}, Secret: "owner-secret"}
	m := &Manager{routes: map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID, runner: runner}}, records: map[string]persistedRecord{record.TaskID: record}, authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{}, resolveModel: func(context.Context, string, gateway.ModelRef) (gateway.ResolvedModel, error) { return resolved, nil }}
	return m, runner, iam.Principal{SubjectID: record.Request.CreatedByUserID, WorkspaceIDs: []string{record.WorkspaceID}}, record
}
func TestTaskComposerFreezesSelectionsAndKeepsGrantsTransient(t *testing.T) {
	m, r, p, record := composerManagerFixture(t)
	resolver := &composerResolver{}
	members := &memberResolver{}
	if err := m.SetSessionComposerResolver(resolver); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSessionMembersResolver(members); err != nil {
		t.Fatal(err)
	}
	q := task.SessionComposerMessage{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", ExpectedAttempt: 4, ExpectedExecutionGeneration: 8, ExpectedRuntimeGeneration: 2, MessageID: "message", Message: "continue", Composer: &native.ComposerSelection{Thinking: &native.ThinkingSelection{ConfigID: "effort", Value: "high"}, Agents: []native.CapabilityReference{{ID: "reviewer", Version: "1"}}}}
	state, err := m.SendComposerMessage(t.Context(), p, q)
	if err != nil || len(state.Items) != 1 {
		t.Fatal(state, err)
	}
	sent := r.commands[0].Command.(port.SessionModelMessageCommand)
	if sent.ExpectedSessionID != "native" || sent.ExpectedAttempt != 4 || sent.ExpectedExecutionGeneration != 8 || sent.ExpectedRuntimeGeneration != 2 {
		t.Fatalf("session scope was not forwarded to Runner: %#v", sent)
	}
	if strings.Contains(string(sent.ModelSelectionJSON), "owner-secret") || !strings.Contains(string(sent.ComposerRuntimeJSON), "owner-secret") || members.calls != 1 {
		t.Fatal("private grant entered frozen model or member dispatch was lost")
	}
	if record.Model.Composer != nil || state.Items[0].ID != "message" {
		t.Fatal("primary Task model changed")
	}
	control := task.SessionComposerControl{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID, WorkNodeID: q.WorkNodeID, SessionQueueControl: queue.SessionQueueControl{ExpectedSessionID: "native", ExpectedCurrentSessionID: "native"}}
	control.Action = "resume"
	control.ExpectedQueueRevision = state.Revision
	if _, err = m.ControlSessionQueue(t.Context(), p, control); err != nil {
		t.Fatal(err)
	}
	if resolver.calls != 2 || members.calls != 2 {
		t.Fatal("resume did not refresh private grants")
	}
	reads := task.SessionComposerQuery{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID, WorkNodeID: q.WorkNodeID, SessionID: "native", Kind: "configuration"}
	if _, err = m.ReadSessionComposer(t.Context(), p, reads); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(r.reads[len(r.reads)-1].ModelSelectionJSON), "owner-secret") {
		t.Fatal("configuration leaked credential")
	}
}
func TestTaskComposerRechecksOwnerPolicyAndRunningMemberScope(t *testing.T) {
	m, r, p, record := composerManagerFixture(t)
	q := task.SessionComposerMessage{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", MessageID: "one", Message: "original"}
	foreign := p
	foreign.SubjectID = "other"
	if _, err := m.SendComposerMessage(t.Context(), foreign, q); !errors.Is(err, policy.ErrForbidden) {
		t.Fatal(err)
	}
	m.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, policy.ErrForbidden }
	if _, err := m.SendComposerMessage(t.Context(), p, q); !errors.Is(err, policy.ErrForbidden) {
		t.Fatal(err)
	}
	control := task.SessionComposerControl{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID, WorkNodeID: q.WorkNodeID}
	control.Action = "pause"
	if _, err := m.ControlSessionQueue(t.Context(), p, control); err != nil {
		t.Fatal("stop must remain available after revoked execution:", err)
	}
	m.authorizeCreation = allowTaskCreationForTest
	r.state.Paused = false
	r.state.Items = []queue.SessionQueueItem{{ID: "one", Text: "original", Status: "running"}}
	if err := m.AuthorizeSessionMember(t.Context(), p, q, "original"); err != nil {
		t.Fatal(err)
	}
	if err := m.AuthorizeSessionMember(t.Context(), p, q, "changed"); !errors.Is(err, task.ErrSessionChanged) {
		t.Fatal("changed text accepted:", err)
	}
	r.state.Paused = true
	if err := m.AuthorizeSessionMember(t.Context(), p, q, "original"); !errors.Is(err, task.ErrSessionChanged) {
		t.Fatal("paused dispatch accepted:", err)
	}
}
