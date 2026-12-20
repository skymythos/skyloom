package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type uncommittedConversationTools struct {
	newConversation api.Conversation
	newTurnID       string
	readCalls       int
}

func (r *uncommittedConversationTools) ResolveTurnTools(context.Context, iam.Principal, string, string, string) ([]agentruntime.RuntimeTool, string, error) {
	r.readCalls++
	return nil, "", workspaceagent.ErrNotFound
}

func (r *uncommittedConversationTools) ResolveNewConversationTools(_ context.Context, _ iam.Principal, conversation api.Conversation, turnID string) ([]agentruntime.RuntimeTool, string, error) {
	r.newConversation, r.newTurnID = conversation, turnID
	return nil, "new conversation tools", nil
}

func TestLocalCapabilitiesBuildsFirstTurnWithoutReadingUncommittedConversation(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	conversation := api.Conversation{ID: "conversation-new", WorkspaceID: "workspace-a", UserID: "user-a", Type: "agent_session", AgentBotID: workspaceagent.FusionBotAgentID}
	accepted := api.Accept{CreateConversation: true, Conversation: conversation, Turn: api.Turn{ID: "turn-new", ConversationID: conversation.ID, WorkspaceID: conversation.WorkspaceID, UserID: conversation.UserID}}
	run := native.RunRequest{ConversationID: conversation.ID, TurnID: accepted.Turn.ID, WorkspaceID: conversation.WorkspaceID}
	tools := &uncommittedConversationTools{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: &localEventRepository{Repository: chattest.NewMemoryRepository()}, SessionCapabilities: &localCapabilityBridge{}, CollaborationTools: tools}})
	// 此处尚未 Accept：读取持久化会话必然返回 not_found，但不能阻止第一条消息。
	_, _, close, err := worker.LocalCapabilities(t.Context(), principal, run, accepted)
	if err != nil {
		t.Fatalf("first turn capability admission failed: %v", err)
	}
	defer close()
	if tools.readCalls != 0 || tools.newConversation.ID != conversation.ID || tools.newConversation.AgentBotID != workspaceagent.FusionBotAgentID || tools.newTurnID != run.TurnID {
		t.Fatalf("unexpected tool admission: %+v", tools)
	}

	// 续聊仍读取原会话；真实读取错误不得当成新会话或有效空结果。
	accepted.CreateConversation = false
	_, _, _, err = worker.LocalCapabilities(t.Context(), principal, run, accepted)
	if !errors.Is(err, workspaceagent.ErrNotFound) || tools.readCalls != 1 {
		t.Fatalf("existing conversation error was hidden: %v, calls=%d", err, tools.readCalls)
	}
}
