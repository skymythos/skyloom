package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	cpruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

type preparerTransport struct {
	requests []api.Request
	users    []string
	response api.Response
	err      error
}

func (t *preparerTransport) CallAgentConversation(_ context.Context, user string, q api.Request) (api.Response, error) {
	t.users = append(t.users, user)
	t.requests = append(t.requests, q)
	return t.response, t.err
}

type preparerActionModes struct {
	user, workspace, conversation string
	maximum                       workspaceagent.ActionMode
	err                           error
}

func (a *preparerActionModes) Settings(_ context.Context, user, workspace, conversation string) (workspaceagent.ActionModeSettings, error) {
	a.user, a.workspace, a.conversation = user, workspace, conversation
	return workspaceagent.ActionModeSettings{WorkspaceMaximum: workspaceagent.VersionedActionMode{Mode: a.maximum}}, a.err
}

func newPreparerFixture(t *testing.T, transport *preparerTransport, modes *preparerActionModes) *workspaceagent.LocalRequestPreparer {
	t.Helper()
	preparer, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals:     workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "model-a", Capabilities: modelv1.Capabilities{ContextWindowTokens: 4096}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256, Summary: "memory-a"}},
		ActionModes:    modes, Transport: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	return preparer
}

func preparerAcceptRequest(create bool) workspaceagent.AcceptRequest {
	return workspaceagent.AcceptRequest{CreateConversation: create,
		Conversation: workspaceagent.Conversation{ID: "conversation-a", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", ActionMode: workspaceagent.ActionModeAutomatic},
		Turn:         workspaceagent.Turn{ID: "turn-a", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock},
		Message:      workspaceagent.Message{Text: "继续执行"},
	}
}

func TestLocalRequestPreparerUsesWorkspacePolicyWithoutRepository(t *testing.T) {
	transport := &preparerTransport{}
	modes := &preparerActionModes{maximum: workspaceagent.ActionModeConfirmEach}
	preparer := newPreparerFixture(t, transport, modes)
	run, err := preparer.Prepare(t.Context(), preparerAcceptRequest(true))
	if err != nil {
		t.Fatal(err)
	}
	if run.ActionMode != string(workspaceagent.ActionModeConfirmEach) || run.Model.ModelID != "model-a" || run.Prompt != "继续执行" || !strings.Contains(run.Context, "memory-a") {
		t.Fatalf("prepared request=%+v", run)
	}
	if modes.user != "user-a" || modes.workspace != "workspace-a" || modes.conversation != "" {
		t.Fatalf("workspace policy scope=%q/%q/%q", modes.user, modes.workspace, modes.conversation)
	}
	if len(transport.requests) != 0 {
		t.Fatalf("new conversation unexpectedly read history: %+v", transport.requests)
	}
}

func TestLocalRequestPreparerLeavesExecutionDeadlineUnset(t *testing.T) {
	for _, create := range []bool{true, false} {
		for _, thread := range []string{"", "thread-a"} {
			transport := &preparerTransport{response: api.Response{Data: json.RawMessage(`{"messages":[]}`)}}
			preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
			request := preparerAcceptRequest(create)
			request.Conversation.ThreadID = thread
			run, err := preparer.Prepare(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if run.TimeoutSeconds != 0 {
				t.Fatalf("create=%v thread=%q: unexpected execution limit %ds", create, thread, run.TimeoutSeconds)
			}
		}
	}
}

// 新建和续轮传递冻结的云端模型容量；历史本机模型在读取/执行前被拒绝。
func TestLocalRequestPreparerPreservesModelCapacity(t *testing.T) {
	for _, create := range []bool{true, false} {
		for _, local := range []bool{false, true} {
			transport := &preparerTransport{response: api.Response{Data: json.RawMessage(`{"messages":[]}`)}}
			preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
			(*preparer.ModelsPtrForTest()) = workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "deepseek-v4.1-flash", Capabilities: modelv1.Capabilities{ContextWindowTokens: 1000000, MaxOutputTokens: 384000}}}
			request := preparerAcceptRequest(create)
			if local {
				request.Turn.Model.LocalMachineID = "machine-a"
			}
			run, err := preparer.Prepare(t.Context(), request)
			if local {
				if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) || len(transport.requests) != 0 {
					t.Fatalf("retired source was used: err=%v reads=%d", err, len(transport.requests))
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			contextWindow, maxOutput := 1000000, 384000
			if run.Model.ContextWindowTokens != contextWindow || run.Model.MaxOutputTokens != maxOutput {
				t.Fatalf("create=%v local=%v: capacity=%d/%d, want %d/%d", create, local, run.Model.ContextWindowTokens, run.Model.MaxOutputTokens, contextWindow, maxOutput)
			}
		}
	}
}

func TestLocalRequestPreparerReadsContinuationFromTransport(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a"},
		Messages: []workspaceagent.Message{{ID: "previous", Role: "assistant", Text: "historical answer"}}}
	data, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	transport := &preparerTransport{response: api.Response{Data: data}}
	preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	run, err := preparer.Prepare(t.Context(), preparerAcceptRequest(false))
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 1 || transport.users[0] != "user-a" || transport.requests[0].Operation != "get" || transport.requests[0].WorkspaceID != "workspace-a" || transport.requests[0].ConversationID != "conversation-a" {
		t.Fatalf("history request=%+v users=%+v", transport.requests, transport.users)
	}
	if !strings.Contains(run.InitialContext, "historical answer") {
		t.Fatalf("history missing from initial context: %q", run.InitialContext)
	}
}

func TestLocalRequestPreparerPreservesHistoryFailure(t *testing.T) {
	transport := &preparerTransport{response: api.Response{Error: "not_found"}}
	preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	_, err := preparer.Prepare(t.Context(), preparerAcceptRequest(false))
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("history error=%v", err)
	}
}

func TestLocalRequestPreparerRejectsMissingTransport(t *testing.T) {
	_, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a"}},
		Models:     workerModelResolver{}, PersonalMemory: workerSnapshotReader{}, ActionModes: &preparerActionModes{},
	})
	if !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("missing transport error=%v", err)
	}
}

func TestLocalRequestPreparerRequiresWorkspacePolicyReader(t *testing.T) {
	_, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals: workerPrincipalResolver{}, Models: workerModelResolver{}, PersonalMemory: workerSnapshotReader{}, Transport: &preparerTransport{},
	})
	if !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("missing policy reader error=%v", err)
	}
}

func TestCallLocalConversationPropagatesInvalidRuntimeTool(t *testing.T) {
	transport := &preparerTransport{err: cpruntime.ErrInvalidRuntimeTool}
	err := workspaceagent.CallLocalConversation(t.Context(), transport, "user-a", api.Request{Operation: "accept", WorkspaceID: "workspace-a"}, nil)
	if !errors.Is(err, cpruntime.ErrInvalidRuntimeTool) {
		t.Fatalf("expected ErrInvalidRuntimeTool, got %v", err)
	}
}

func TestLocalRequestPreparerIncludesSessionArtifactDirectoryRules(t *testing.T) {
	preparer := newPreparerFixture(t, &preparerTransport{}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	run, err := preparer.Prepare(t.Context(), preparerAcceptRequest(true))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"inputs/", "repositories/", "artifacts/", "禁止在会话根目录", "artifacts/outputs/"} {
		if !strings.Contains(run.Context, want) {
			t.Errorf("prepared run.Context missing %q: %s", want, run.Context)
		}
	}
}
