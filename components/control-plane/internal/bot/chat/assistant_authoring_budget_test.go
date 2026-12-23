package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func authoringMessageText(instruction string) string {
	payload, _ := json.Marshal(map[string]any{
		"title": "编写 Skill",
		"page":  map[string]any{"pageId": "marketplace.skills", "view": map[string]string{"operation": "create", "type": "skill"}},
		"authoring": map[string]string{
			"requestId":   "authoring-budget",
			"instruction": instruction,
		},
	})
	return "请按我的要求编写" + workspaceagent.AssistantPageContextStart + string(payload) + workspaceagent.AssistantPageContextEnd
}

func TestStartTurnAuthoringBudgetKeepsNormalChatAt32KiB(t *testing.T) {
	for _, test := range []struct {
		name             string
		text             string
		conversationType workspaceagent.ConversationType
		wantErr          bool
	}{
		{"normal chat over 32 KiB", strings.Repeat("a", (32<<10)+1), workspaceagent.ConversationTypeAssistantChat, true},
		{"authoring draft within independent budget", authoringMessageText(strings.Repeat("a", 64<<10)), workspaceagent.ConversationTypeAssistantChat, false},
		{"authoring marker in agent session", authoringMessageText(strings.Repeat("a", 64<<10)), workspaceagent.ConversationTypeAgentSession, true},
		{"authoring draft over independent budget", authoringMessageText(strings.Repeat("a", (4<<20)+1)), workspaceagent.ConversationTypeAssistantChat, true},
		{"authoring marker without instruction", strings.Repeat("a", 33<<10) + authoringMessageText(""), workspaceagent.ConversationTypeAssistantChat, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _ := workspaceagent.New(chattest.NewMemoryRepository())
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
				WorkspaceID: "workspace-a", UserID: "user-a", Text: test.text, IdempotencyKey: "authoring-budget",
				ConversationType: test.conversationType, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
			})
			if test.wantErr {
				if err == nil {
					t.Fatalf("accepted %d bytes without error", len(test.text))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if accepted.Message.Text != test.text {
				t.Fatal("编写草稿必须完整冻结，不能被截断")
			}
		})
	}
}

func TestEditQueuedAgentMessageRejectsAuthoringBudget(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "普通 Agent 请求",
		IdempotencyKey: "agent-queue", ConversationType: workspaceagent.ConversationTypeAgentSession,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service})
	_, err = application.EditQueuedMessage(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, workspaceagent.EditQueuedMessageRequest{
		WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID,
		ExpectedRevision: accepted.Turn.Revision, Text: authoringMessageText(strings.Repeat("a", 64<<10)),
	})
	if err == nil {
		t.Fatal("普通 Agent 会话不能借编写标记扩大排队消息预算")
	}
}

func TestEditQueuedMessageAcceptsFrozenAuthoringDraft(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: authoringMessageText("初始草稿"),
		IdempotencyKey: "authoring-queue", ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service})
	workspace := workspaceagent.EditQueuedMessageRequest{
		WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID,
		ExpectedRevision: accepted.Turn.Revision,
	}
	workspace.Text = authoringMessageText(strings.Repeat("a", 64<<10))
	if _, err = application.EditQueuedMessage(t.Context(), principal, workspace); err != nil {
		t.Fatalf("已冻结的编写草稿应允许排队编辑: %v", err)
	}
	workspace.Text = strings.Repeat("a", (32<<10)+1)
	if _, err = application.EditQueuedMessage(t.Context(), principal, workspace); err == nil {
		t.Fatal("普通排队消息仍须保持 32 KiB 上限")
	}
}
