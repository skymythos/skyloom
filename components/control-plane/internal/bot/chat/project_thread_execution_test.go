package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectThreadUsesIndependentRuntimeAndOwnLatestModel(t *testing.T) {
	for _, runtimeID := range []string{"pi", "claude", "codex", "deepseek", "qwen"} {
		t.Run(runtimeID, func(t *testing.T) {
			f := newThreadToolFixture(t, runtimeID)
			f.repo.thread.ModelRef = &api.ThreadModelRef{GatewayID: "child", Model: "first"}
			if _, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"第一轮"}`, "first"); err != nil {
				t.Fatal(err)
			}
			accepted, err := f.app.SubmitTurn(t.Context(), f.principal, workspaceagent.SubmitTurnRequest{
				WorkspaceID: f.turn.WorkspaceID, ConversationID: f.repo.thread.ID,
				ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "切换子模型", IdempotencyKey: "child-model",
				ModelRef: &workspaceagent.ModelRef{GatewayID: "child", Model: "second"},
			})
			if err != nil || accepted.Conversation.RuntimeID != runtimeID {
				t.Fatalf("child selection: %+v %v", accepted, err)
			}
			if _, err = f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"继续"}`, "next"); err != nil {
				t.Fatal(err)
			}
			detail, err := f.app.GetConversation(t.Context(), f.principal, f.turn.WorkspaceID, f.repo.thread.ID)
			if err != nil || len(detail.Turns) != 3 {
				t.Fatalf("child history: %+v %v", detail, err)
			}
			last := detail.Turns[2]
			if detail.Conversation.RuntimeID != runtimeID || last.Model.GatewayID != "child" || last.Model.LogicalModel != "second" {
				t.Fatalf("inherited parent or initial model: %+v %+v", detail.Conversation, last.Model)
			}
			parent, err := f.repo.GetConversationBinding(t.Context(), f.principal.SubjectID, f.turn.ConversationID)
			if err != nil || parent.RuntimeID != "codex" {
				t.Fatalf("parent runtime changed: %+v %v", parent, err)
			}
		})
	}
}

func TestProjectThreadCreateValidatesExecutionBeforeWorkspaceMutation(t *testing.T) {
	for _, arguments := range []string{
		`{"title":"标题","objective":"目标","runtimeId":"missing"}`,
		`{"title":"标题","objective":"目标","modelRef":{"gatewayId":"","model":"x"}}`,
		`{"title":"标题","objective":"目标","modelRef":{"gatewayId":"g","model":" "}}`,
	} {
		f := newThreadToolFixture(t)
		if _, err := f.call(t, "project_thread_create__v1", arguments, "invalid-selection"); err == nil {
			t.Fatalf("accepted invalid selection: %s", arguments)
		}
		for _, request := range f.repo.requests {
			if request.Operation == "project.thread.create" {
				t.Fatal("invalid selection reached workspace")
			}
		}
	}
}

func TestProjectThreadSubmissionRejectsWrongChildBinding(t *testing.T) {
	f := newThreadToolFixture(t)
	child, err := f.repo.GetConversationBinding(t.Context(), f.principal.SubjectID, f.repo.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*workspaceagent.Conversation){
		func(c *workspaceagent.Conversation) { c.RuntimeID = "missing" },
		func(c *workspaceagent.Conversation) { c.ID = "other" },
		func(c *workspaceagent.Conversation) { c.ThreadID = "other" },
		func(c *workspaceagent.Conversation) { c.ParentConversationID = "other" },
		func(c *workspaceagent.Conversation) { c.WorkspaceID = "other" },
		func(c *workspaceagent.Conversation) { c.UserID = "other" },
	} {
		wrong := child
		mutate(&wrong)
		if _, err := workspaceagent.ProjectThreadSubmission(f.turn, wrong, f.repo.thread, "key", "工作"); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("accepted wrong child: %+v %v", wrong, err)
		}
	}
	if _, err := workspaceagent.ProjectThreadSubmission(f.turn, child, f.repo.thread, "key", " "); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("accepted empty submission: %v", err)
	}
	request, err := workspaceagent.ProjectThreadSubmission(f.turn, child, f.repo.thread, "key", "工作")
	if err != nil || request.ModelRef != nil || request.Thinking != nil || request.RuntimeID != child.RuntimeID {
		t.Fatalf("inherited parent settings: %+v %v", request, err)
	}
}

func TestProjectThreadSendPreservesBindingFailureBeforeSubmission(t *testing.T) {
	f := newThreadToolFixture(t)
	wrong := f.turn
	wrong.ConversationID = "other-main"
	result, err := f.app.SendProjectThreadToolForTest(t.Context(), f.principal, wrong, f.repo.thread, "invalid-binding", "工作")
	if !errors.Is(err, workspaceagent.ErrInvalid) || result != nil {
		t.Fatalf("binding failure was not preserved: %s %v", result, err)
	}
	child, err := f.repo.GetConversation(t.Context(), f.principal.SubjectID, f.turn.WorkspaceID, f.repo.thread.ID)
	if err != nil || len(child.Turns) != 0 || len(child.Messages) != 0 || f.repo.source != "" || len(f.models.selected) != 0 {
		t.Fatalf("invalid binding reached submission: %+v source=%q models=%+v err=%v", child, f.repo.source, f.models.selected, err)
	}
}

func TestThreadExecutionValidationRejectsMalformedSelection(t *testing.T) {
	f := newThreadToolFixture(t)
	for _, raw := range []string{
		`{`, `{"runtimeId":"unknown"}`, `{"runtimeId":" pi"}`,
		`{"modelRef":{"gatewayId":" ","model":"m"}}`,
		`{"modelRef":{"gatewayId":"g","model":""}}`,
		`{"modelRef":{"gatewayId":"g","model":"m\n"}}`,
		`{"modelRef":{"gatewayId":"` + strings.Repeat("g", 201) + `","model":"m"}}`,
		`{"modelRef":{"gatewayId":"g","model":"` + strings.Repeat("m", 513) + `"}}`,
	} {
		err := f.app.ValidateThreadExecutionForTest(t.Context(), f.principal, api.Request{WorkspaceID: f.turn.WorkspaceID, Value: json.RawMessage(raw)})
		if !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("selection %s: %v", raw, err)
		}
	}
	for _, runtimeID := range []string{"", "pi", "claude", "codex"} {
		value, _ := json.Marshal(api.ThreadCreate{RuntimeID: runtimeID, ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: "selected"}})
		if err := f.app.ValidateThreadExecutionForTest(t.Context(), f.principal, api.Request{WorkspaceID: f.turn.WorkspaceID, Value: value}); err != nil {
			t.Fatalf("runtime %s: %v", runtimeID, err)
		}
	}
}

type deniedThreadModels struct {
	workerModelResolver
	err error
}

func (m deniedThreadModels) LockModel(context.Context, workspaceagent.ModelRef, string) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{}, m.err
}

func TestThreadExecutionValidationPreservesModelFailure(t *testing.T) {
	f := newThreadToolFixture(t)
	q := api.Request{WorkspaceID: f.turn.WorkspaceID, Value: json.RawMessage(`{"runtimeId":"claude","modelRef":{"gatewayId":"g","model":"m"}}`)}
	(*f.app.ModelsPtrForTest()) = workerModelResolver{}
	if err := f.app.ValidateThreadExecutionForTest(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing model selection port: %v", err)
	}
	(*f.app.ModelsPtrForTest()) = deniedThreadModels{err: workspaceagent.ErrPersonalCredentialUnavailable}
	if err := f.app.ValidateThreadExecutionForTest(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("model failure hidden: %v", err)
	}
}
