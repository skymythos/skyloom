package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func mainInputTestRequest(f *threadToolFixture, key string) workspaceagent.SubmitTurnRequest {
	return workspaceagent.SubmitTurnRequest{WorkspaceID: f.turn.WorkspaceID, ConversationID: f.turn.ConversationID, Text: "补充验收要求", IdempotencyKey: key, ModelRef: &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel}}
}

// 空闲主会话仍复用现有上下文、个人模型和请求幂等链，不能跳过原发送授权。
func TestSubmitMainInputIdleReusesSubmissionAndRejectsChangedReplay(t *testing.T) {
	f := newThreadToolFixture(t)
	q := mainInputTestRequest(f, "main-input-idle")
	q.ProjectRole = "main"
	first, err := f.app.SubmitMainInput(t.Context(), f.principal, q)
	if err != nil || first.Message.Text != q.Text || first.Conversation.RuntimeID != "codex" {
		t.Fatalf("idle input changed existing runtime or failed: %+v %v", first, err)
	}
	second, err := f.app.SubmitMainInput(t.Context(), f.principal, q)
	if err != nil || second.Message.ID != first.Message.ID || second.Turn.ID != first.Turn.ID {
		t.Fatalf("input retry changed stable message/turn: %+v %v", second, err)
	}
	q.Text = "不同输入"
	if _, err := f.app.SubmitMainInput(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("same key accepted different input: %v", err)
	}
}

func TestSubmitMainInputRequiresAuthoritativeProjectMain(t *testing.T) {
	for _, scenario := range []string{"quick-chat", "thread", "ordinary-discussion", "employee", "foreign-user", "archived-project", "wrong-main", "forged-project-role"} {
		t.Run(scenario, func(t *testing.T) {
			f := newThreadToolFixture(t)
			q := mainInputTestRequest(f, "scope-"+scenario)
			f.repo.Mu.Lock()
			c := f.repo.Conversations[q.ConversationID]
			switch scenario {
			case "quick-chat":
				c.ProjectID = ""
			case "thread":
				c.ThreadID = "thread-a"
			case "ordinary-discussion":
				c.ProjectRole = "discussion"
			case "wrong-main":
				f.repo.project.MainConversationID = "another-main"
			case "employee":
				c.AgentBotID = "employee-bot"
			case "foreign-user":
				c.UserID = "foreign"
			case "archived-project":
				f.repo.project.Archived = true
			case "forged-project-role":
				c.ThreadID, q.ProjectRole = "thread-a", "main"
			}
			f.repo.Conversations[c.ID] = c
			f.repo.Mu.Unlock()
			if _, err := f.app.SubmitMainInput(t.Context(), f.principal, q); err == nil {
				t.Fatal("non-main scope entered durable steering")
			}
		})
	}
}

func TestMainInputOmittedConfigurationInheritsFrozenExecution(t *testing.T) {
	turn := workspaceagent.Turn{Model: testModelLock, WorkMode: workspaceagent.WorkModePlan, Thinking: &native.ThinkingSelection{ConfigID: "reasoning", Value: "high"}, MCPSelection: &artifactruntime.Selection{}, SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "frozen", ReleaseVersion: "v1"}}}
	conversation := workspaceagent.Conversation{RuntimeID: "pi", ActionMode: workspaceagent.ActionModeAutomatic}
	var q workspaceagent.SubmitTurnRequest
	if err := workspaceagent.BindMainInputConfiguration(&q, turn, conversation); err != nil || q.WorkMode != workspaceagent.WorkModePlan || q.ModelRef == nil || !workspaceagent.SameRequestedModel(turn.Model, q.ModelRef) || !workspaceagent.SameThinking(turn.Thinking, q.Thinking) || !workspaceagent.SameMCPSelection(turn.MCPSelection, q.MCPSelection) || q.Thinking == turn.Thinking || q.MCPSelection == turn.MCPSelection || len(q.SkillReferences) != 0 {
		t.Fatalf("omitted config changed or aliased frozen execution: %+v %v", q, err)
	}
	q.SkillReferences = []workspaceagent.SkillReference{{CapabilityID: "frozen", ReleaseVersion: "v1"}}
	if err := workspaceagent.BindMainInputConfiguration(&q, turn, conversation); err != nil {
		t.Fatalf("same frozen skill selection rejected: %v", err)
	}
}

func TestSubmitMainInputRejectsUnsupportedBusyRuntimeAndChangedConfiguration(t *testing.T) {
	f, _, _ := newDispatchFixture(t)
	q := mainInputTestRequest(f, "busy-old-runtime")
	if _, err := f.app.SubmitMainInput(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrMainInputUnsupported) {
		t.Fatalf("old runtime busy input was falsely accepted: %v", err)
	}
	for _, scenario := range []string{"model", "runtime", "thinking", "work-mode", "action-mode", "new-skill"} {
		t.Run(scenario, func(t *testing.T) {
			q := mainInputTestRequest(f, "changed-"+scenario)
			f.repo.Mu.Lock()
			c := f.repo.Conversations[q.ConversationID]
			c.RuntimeID = "pi"
			f.repo.Conversations[c.ID] = c
			f.repo.Mu.Unlock()
			switch scenario {
			case "model":
				q.ModelRef.Model = "other-model"
			case "runtime":
				q.RuntimeID = "claude"
			case "thinking":
				q.Thinking = &native.ThinkingSelection{ConfigID: "thinking", Value: "high"}
			case "work-mode":
				q.WorkMode = workspaceagent.WorkModePlan
			case "action-mode":
				q.ActionMode = workspaceagent.ActionModeConfirmEach
			case "new-skill":
				q.SkillReferences = []workspaceagent.SkillReference{{CapabilityID: "new-skill", ReleaseVersion: "v1"}}
			}
			if _, err := f.app.SubmitMainInput(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrMainInputConfiguration) {
				t.Fatalf("busy configuration changed: %v", err)
			}
		})
	}
}

func TestMainInputRejectsQuestionRetryAndThreadContinuationChannels(t *testing.T) {
	for _, scenario := range []string{"question", "retry", "user-thread", "internal-thread"} {
		f := newThreadToolFixture(t)
		q := mainInputTestRequest(f, scenario)
		switch scenario {
		case "question":
			q.QuestionResponse = &workspaceagent.QuestionResponse{}
		case "retry":
			q.RetryTurnID = "old-turn"
		case "user-thread":
			q.UserThreadContinuation = true
		case "internal-thread":
			q.ThreadSourceTurnID = "internal-source"
		}
		if _, err := f.app.SubmitMainInput(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%s entered main input channel: %v", scenario, err)
		}
	}
}
