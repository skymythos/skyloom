package application

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	task "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"testing"
)

type memberFixture struct {
	calls      []collaboration.DirectDispatchRequest
	reconciles []collaboration.InvocationRequest
	authorized bool
	tool       agentruntime.RuntimeTool
}

func (f *memberFixture) AuthorizeSessionMember(context.Context, iam.Principal, task.SessionComposerMessage, string) error {
	if !f.authorized {
		return task.ErrSessionChanged
	}
	return nil
}
func (f *memberFixture) SessionMemberContext(context.Context, iam.Principal, task.SessionComposerMessage) (string, string, error) {
	return "project", "codex", nil
}
func (f *memberFixture) PrepareConversation(_ context.Context, _ iam.Principal, q chat.PrepareConversationRequest) (chat.ConversationDetail, error) {
	return chat.ConversationDetail{Conversation: chat.Conversation{ID: "members-conversation", WorkspaceID: q.WorkspaceID}}, nil
}
func (f *memberFixture) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return iam.Principal{SubjectID: "owner"}, nil
}
func (f *memberFixture) Open(_ context.Context, _ iam.Principal, _ string, _ string, _ string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	f.tool = tools[0]
	return native.MCPServer{Name: "members", URL: "http://bridge", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "private-grant"}}}, func() {}, nil
}
func (f *memberFixture) PrepareDirectMember(_ context.Context, _ iam.Principal, q collaboration.DirectDispatchRequest, _ *collaboration.ExecutionBinding) (collaboration.Session, error) {
	return collaboration.Session{ID: "member-" + q.AgentAssetID, Agent: collaboration.AgentLock{AssetID: q.AgentAssetID, DisplayName: "Design member", ReleaseVersion: q.ReleaseVersion}}, nil
}
func (f *memberFixture) DispatchDirect(_ context.Context, _ iam.Principal, q collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error) {
	f.calls = append(f.calls, q)
	_, id := collaboration.DirectInvocationIDs("owner", q.WorkspaceID, q.ConversationID, q.IdempotencyKey)
	return collaboration.DirectDispatchResult{Invocation: collaboration.InvocationResult{InvocationID: id, SessionID: q.SessionID, ExecutionID: "independent-execution", Status: collaboration.SessionWorking}}, nil
}
func (f *memberFixture) LookupInvocation(_ context.Context, _ iam.Principal, q collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{InvocationID: q.InvocationID, SessionID: q.SessionID, ExecutionID: "independent-execution", Status: collaboration.SessionReady, Text: "member output"}, nil
}
func (f *memberFixture) ReconcileInvocationState(_ context.Context, _ string, q collaboration.InvocationRequest) (collaboration.ReconcileState, error) {
	f.reconciles = append(f.reconciles, q)
	return collaboration.ReconcileTerminal, nil
}
func memberBridge(t *testing.T) (*taskMemberBridge, *memberFixture, task.SessionComposerMessage) {
	t.Helper()
	f := &memberFixture{authorized: true}
	b := &taskMemberBridge{scope: f, conversations: f, roles: f, bridge: f, principals: f}
	q := task.SessionComposerMessage{WorkspaceID: "ws", TaskID: "task", WorkNodeID: "node", SessionID: "native-main", MessageID: "message", Message: "design", Composer: &native.ComposerSelection{Agents: []native.CapabilityReference{{ID: "designer", Version: "1.0.0"}}}}
	t.Cleanup(func() {
		b.mu.Lock()
		grants := make([]*taskMemberGrant, 0, len(b.grants))
		for _, g := range b.grants {
			grants = append(grants, g)
		}
		b.mu.Unlock()
		for _, g := range grants {
			g.cancel()
		}
	})
	return b, f, q
}
func memberCall(f *memberFixture, action, id, text string) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]string{"messageId": id, "text": text, "action": action})
	return f.tool.Execute(context.Background(), agentruntime.RuntimeToolCall{WorkspaceID: "ws", TurnID: "message", Name: "skymythos_task_members__v1", Arguments: body})
}
func TestTaskMembersArePreparedWithoutDispatchAndKeepPrimaryScope(t *testing.T) {
	t.Parallel()
	b, f, q := memberBridge(t)
	p := iam.Principal{SubjectID: "owner"}
	server, err := b.OpenSessionMembers(context.Background(), p, q, task.ModelSelection{})
	if err != nil || server == nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatal("member ran at queue admission")
	}
	server2, err := b.OpenSessionMembers(context.Background(), p, q, task.ModelSelection{})
	if err != nil || server2.URL != server.URL {
		t.Fatal("grant not reused")
	}
	reply, err := memberCall(f, "start", "message", "edited body")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].ConversationID != "members-conversation" || f.calls[0].SessionID == q.SessionID || f.calls[0].AgentAssetID != "designer" {
		t.Fatalf("member replaced primary: %#v", f.calls)
	}
	var state taskMemberReply
	if json.Unmarshal(reply, &state) != nil || state.Status != "working" {
		t.Fatal(string(reply))
	}
	reply, err = memberCall(f, "observe", "message", "edited body")
	if err != nil || json.Unmarshal(reply, &state) != nil || state.Status != "ready" || state.Members[0].Text != "member output" {
		t.Fatal(string(reply), err)
	}
}
func TestTaskMemberDispatchFencesStaleScopeAndCancelTargetsCapturedMember(t *testing.T) {
	t.Parallel()
	b, f, q := memberBridge(t)
	if _, err := b.OpenSessionMembers(context.Background(), iam.Principal{SubjectID: "owner"}, q, task.ModelSelection{}); err != nil {
		t.Fatal(err)
	}
	if _, err := memberCall(f, "start", "foreign-message", "text"); err == nil {
		t.Fatal("foreign message admitted")
	}
	f.authorized = false
	if _, err := memberCall(f, "start", "message", "text"); err == nil {
		t.Fatal("stale task admitted")
	}
	if len(f.calls) != 0 {
		t.Fatal("stale task started member")
	}
	if _, err := memberCall(f, "cancel", "message", "text"); err != nil {
		t.Fatal(err)
	}
	if len(f.reconciles) != 1 || f.reconciles[0].SessionID != "member-designer" {
		t.Fatal("cancel escaped original member")
	}
}
