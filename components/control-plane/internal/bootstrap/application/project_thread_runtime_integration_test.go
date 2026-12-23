package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestPiMainCreatesIndependentRuntimeThreadsAcrossHTTPAndRunnerRestart(t *testing.T) {
	f := newProjectThreadRunnerFixture(t)
	var project api.Project
	f.request(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "异构执行", "kind": "project"}, 200, &project)
	var main workspaceagent.ConversationDetail
	f.request(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": project.ID}, 200, &main)
	if main.Conversation.RuntimeID != "pi" {
		t.Fatalf("new main runtime: %+v", main.Conversation)
	}
	f.request(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": project.ID, "conversationId": main.Conversation.ID}, 200, nil)
	threads := make([]api.Thread, 0, 3)
	for _, runtimeID := range []string{"pi", "claude", "codex"} {
		var thread api.Thread
		f.request(http.MethodPost, "project-thread-create", map[string]any{
			"workspaceId": "workspace", "projectId": project.ID, "parentConversationId": main.Conversation.ID,
			"title": runtimeID, "objective": "验证独立执行配置", "repositories": []string{},
			"runtimeId": runtimeID, "modelRef": map[string]string{"gatewayId": "gateway-fixture", "model": "fixture"},
		}, 200, &thread)
		if thread.RuntimeID != runtimeID || thread.ModelRef == nil || thread.ModelRef.Model != "fixture" {
			t.Fatalf("lost independent selection: %+v", thread)
		}
		f.assertActualThreadExecution(thread)
		threads = append(threads, thread)
	}
	f.stop()
	f.start()
	for _, expected := range threads {
		thread := f.thread(project.ID, expected.ID)
		var detail workspaceagent.ConversationDetail
		f.request(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+thread.ID, nil, 200, &detail)
		if thread.RuntimeID != expected.RuntimeID || detail.Conversation.RuntimeID != expected.RuntimeID || detail.Conversation.ParentConversationID != main.Conversation.ID || len(detail.Turns) != 1 {
			t.Fatalf("restart changed execution identity: %+v %+v", thread, detail)
		}
	}
	var restored workspaceagent.ConversationDetail
	f.request(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+main.Conversation.ID, nil, 200, &restored)
	if restored.Conversation.RuntimeID != "pi" || len(restored.Turns) != 0 {
		t.Fatalf("child execution modified main: %+v", restored)
	}
}

type changingThreadSelectionModels struct {
	dualEndApplicationModels
	unavailable bool
}

func (m *changingThreadSelectionModels) LockModel(ctx context.Context, ref workspaceagent.ModelRef, runtimeID string) (workspaceagent.ModelLock, error) {
	if m.unavailable {
		return workspaceagent.ModelLock{}, workspaceagent.ErrInvalid
	}
	return m.dualEndApplicationModels.LockModel(ctx, ref, runtimeID)
}

func TestThreadCreationReplayUsesPersistedCommandBeforeChangedModelCatalog(t *testing.T) {
	f := newProjectThreadRunnerFixture(t)
	var project api.Project
	f.request(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "创建重放", "kind": "project"}, 200, &project)
	var main workspaceagent.ConversationDetail
	f.request(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": project.ID}, 200, &main)
	turns, err := workspaceagent.New(f.local)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(dualEndPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	models := &changingThreadSelectionModels{}
	app, err := workspaceagent.NewApplication(turns, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	input := api.ThreadCreate{ParentConversationID: main.Conversation.ID, Title: "独立执行", Objective: "重放创建", Repositories: []string{}, RuntimeID: "claude", ModelRef: &api.ThreadModelRef{GatewayID: "gateway-fixture", Model: "fixture"}}
	value, _ := json.Marshal(input)
	q := api.Request{Operation: "project.thread.create", WorkspaceID: "workspace", ProjectID: project.ID, ConversationID: "replayed-thread", IdempotencyKey: "same-create", Value: value}
	first, err := app.ProjectOperation(t.Context(), f.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	models.unavailable = true
	replayed, err := app.ProjectOperation(t.Context(), f.owner, q)
	if err != nil || string(replayed) != string(first) {
		t.Fatalf("catalog change invalidated persisted command: %s %v", replayed, err)
	}
	input.ModelRef.Model = "different"
	q.Value, _ = json.Marshal(input)
	if _, err = app.ProjectOperation(t.Context(), f.owner, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("changed model lost idempotency conflict: %v", err)
	}
}
