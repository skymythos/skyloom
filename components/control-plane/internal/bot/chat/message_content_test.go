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
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func contentCandidate(text string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "result", "props": map[string]string{"title": "结果", "text": text}}}})
	return raw
}

func equalContent(a, b []contentv1.Part) bool {
	var first, second any
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	_ = json.Unmarshal(x, &first)
	_ = json.Unmarshal(y, &second)
	return reflect.DeepEqual(first, second)
}

type contentRuntime struct {
	text    string
	failure error
}

func (r contentRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	tool := localTool(tools, "skymythos_ui_present__v1")
	for _, value := range []string{"初稿", "完成"} {
		_, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{WorkspaceID: request.WorkspaceID, TurnID: request.TurnID, SourceCallID: "same-call", Name: "skymythos_ui_present__v1", Arguments: contentCandidate(value)})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
	}
	return agentruntime.RuntimeResult{Text: r.text}, r.failure
}

func runContentWorker(t *testing.T, runtime contentRuntime) workspaceagent.ConversationDetail {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "结果可视化", IdempotencyKey: "content", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}, WorkerID: "content-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); !processed || err != nil {
		t.Fatalf("worker=%v,%v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestWorkerFormalContentPersistsUIOnlyAndNeverPublishesFailedUI(t *testing.T) {
	detail := runContentWorker(t, contentRuntime{})
	if len(detail.Messages) != 2 || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatal(detail)
	}
	message := detail.Messages[1]
	if len(message.Content) != 1 || message.Content[0].Type != "ui" || message.Content[0].Revision != 2 || message.Text != "" || message.ContentRevision != 1 {
		t.Fatal(message)
	}
	var terminal struct {
		Message workspaceagent.Message `json:"message"`
	}
	if err := json.Unmarshal(detail.Events[len(detail.Events)-1].Data, &terminal); err != nil || !reflect.DeepEqual(terminal.Message.Content, message.Content) {
		t.Fatal(terminal, err)
	}
	failed := runContentWorker(t, contentRuntime{failure: errors.New("provider failed")})
	if len(failed.Messages) != 1 || failed.Turns[0].Status != workspaceagent.TurnFailed {
		t.Fatal(failed)
	}
}

func TestLegacyContentUsesOnlySuccessfulTurnAndHonorsExplicitEmpty(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"uiArtifacts": []workspaceagent.UIArtifact{{ToolCallID: "legacy", Candidate: contentCandidate("旧结果")}}})
	detail := workspaceagent.WithMessageContent(workspaceagent.ConversationDetail{
		Messages: []workspaceagent.Message{{Role: "assistant", TurnID: "good", Text: "结论"}, {Role: "assistant", TurnID: "bad", Text: "失败"}, {Role: "assistant", TurnID: "good", Content: []contentv1.Part{}}},
		Events:   []workspaceagent.Event{{TurnID: "good", Type: workspaceagent.EventTurnSucceeded, Data: raw}, {TurnID: "bad", Type: workspaceagent.EventTurnFailed, Data: raw}},
	})
	if len(detail.Messages[0].Content) != 2 || detail.Messages[0].Content[0].Type != "ui" || detail.Messages[0].Content[1].Text != "结论" {
		t.Fatal(detail.Messages)
	}
	if len(detail.Messages[1].Content) != 1 || detail.Messages[1].Content[0].Type != "text" || detail.Messages[2].Content == nil || len(detail.Messages[2].Content) != 0 {
		t.Fatal(detail.Messages)
	}
}

func TestPostgresFormalContentSurvivesReloadForkAndRepeatedMigration(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "formal-content")
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "visualize", IdempotencyKey: "content", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "content", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	parts := chatcontent.FromResult("结论", []contentv1.Artifact{{ToolCallID: "result", Candidate: contentCandidate("数据库结果")}})
	message := workspaceagent.Message{ID: "formal-result", Role: "assistant", Text: "结论", Content: parts, ContentRevision: 3, CreatedAt: time.Now().UTC()}
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &message})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := service.GetConversation(t.Context(), user, workspace, accepted.Conversation.ID)
	if err != nil || !equalContent(detail.Messages[1].Content, parts) || detail.Messages[1].ContentRevision != 3 {
		t.Fatal(detail, err)
	}
	child := accepted.Conversation
	child.ID, child.ParentConversationID, child.ParentMessageID = "formal-fork", accepted.Conversation.ID, message.ID
	message.ID, message.ConversationID = "formal-fork-result", child.ID
	if _, err = repository.ForkConversation(t.Context(), child, []workspaceagent.Message{message}); err != nil {
		t.Fatal(err)
	}
	fork, err := service.GetConversation(t.Context(), user, workspace, child.ID)
	if err != nil || len(fork.Messages) != 1 || !equalContent(fork.Messages[0].Content, parts) || fork.Messages[0].ContentRevision != 3 {
		t.Fatal(fork, err)
	}
}

func TestMessageJSONPreservesExplicitEmptyContent(t *testing.T) {
	for _, content := range [][]contentv1.Part{nil, {}} {
		raw, err := json.Marshal(workspaceagent.Message{Text: "旧文本", Content: content})
		if err != nil {
			t.Fatal(err)
		}
		var decoded workspaceagent.Message
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if (decoded.Content == nil) != (content == nil) {
			t.Fatalf("empty body changed meaning: %s", raw)
		}
	}
}

func TestMessageContentEncodingFailureRejectsCompletion(t *testing.T) {
	bad := &workspaceagent.Message{ID: "invalid", Role: "assistant", Text: "fallback", Content: []contentv1.Part{{Type: "ui", ID: "bad", Candidate: json.RawMessage(`{`)}}}
	if _, err := workspaceagent.ContentJSON(*bad); err == nil {
		t.Fatal("invalid body silently became SQL NULL")
	}
	if workspaceagent.ValidAssistantMessageForTest(bad) || workspaceagent.ValidAssistantMessageForTest(nil) || workspaceagent.ValidAssistantMessageForTest(&workspaceagent.Message{ID: "empty", Role: "assistant"}) {
		t.Fatal("invalid completion accepted")
	}
}

type contentSidecarRuntime struct{ terminal agentbotv1.Event }

func (r contentSidecarRuntime) RunAgentSidecar(_ context.Context, _ identity.Principal, request agentbotv1.SidecarRunRequest) (agentbotv1.Event, error) {
	for _, message := range request.History {
		if strings.TrimSpace(message.Text) == "" {
			return agentbotv1.Event{}, errors.New("empty runtime history")
		}
	}
	return r.terminal, nil
}

func TestNativeSidecarFormalContentPreservesOrderAndUIOnly(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	models := workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}
	app, _ := workspaceagent.NewApplication(service, contexts, models)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "parent", IdempotencyKey: "parent", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	parts := chatcontent.FromResult("", []contentv1.Artifact{{ToolCallID: "sidecar", Candidate: contentCandidate("侧聊结果")}})
	lease, _ := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "parent", LeaseTTL: time.Minute})
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "ui-parent", Role: "assistant", Content: parts, ContentRevision: 1, CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"content": parts})
	if err = app.SetSidecar(workspaceagent.SidecarConfig{Runtime: &sidecarRuntime{}, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}, AgentSessions: contentSidecarRuntime{terminal: agentbotv1.Event{Kind: "completed", Data: raw}}}); err != nil {
		t.Fatal(err)
	}
	result, err := app.SendSidecar(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, workspaceagent.SidecarSendRequest{WorkspaceID: "workspace-a", ParentConversationID: accepted.Conversation.ID, ParentMessageID: "ui-parent", Text: "visualize", Messages: []workspaceagent.SidecarMessage{{Role: "user", Text: "first"}, {Role: "assistant", Content: parts, ContentRevision: 1}}})
	if err != nil || !reflect.DeepEqual(result.Content, parts) || result.Text != "" || result.ContentRevision != 1 {
		t.Fatal(result, err)
	}
}

func TestTextRuntimeProjectionHonorsFormalBodyAndSkipsUIOnly(t *testing.T) {
	parts := chatcontent.FromResult("", []contentv1.Artifact{{ToolCallID: "display", Candidate: contentCandidate("展示")}})
	history := workspaceagent.BoundedRuntimeHistory([]workspaceagent.Message{{Role: "user", Text: "问题"}, {Role: "assistant", Text: "旧文字", Content: parts}, {Role: "assistant", Text: "旧文字", Content: []contentv1.Part{}}}, 0)
	if len(history) != 1 || history[0].Text != "问题" {
		t.Fatal(history)
	}
	if got := workspaceagent.MessageRuntimeText(workspaceagent.Message{Role: "assistant", Text: "旧文字", Content: chatcontent.FromResult("新正文", nil)}); got != "新正文" {
		t.Fatal(got)
	}
	large := make([]workspaceagent.SidecarMessage, 9)
	for i := range large {
		large[i] = workspaceagent.SidecarMessage{Role: "user", Text: strings.Repeat("x", 32<<10)}
	}
	for name, values := range map[string][]workspaceagent.SidecarMessage{
		"empty user":   {{Role: "user", Content: parts}},
		"empty legacy": {{Role: "assistant"}},
		"invalid role": {{Role: "system", Content: parts}},
		"long text":    {{Role: "assistant", Text: strings.Repeat("x", (32<<10)+1)}},
		"total limit":  large,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := workspaceagent.SidecarRuntimeTranscript(values); !errors.Is(err, workspaceagent.ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}

func TestSidecarEmptyContentSurvivesTranscriptJSON(t *testing.T) {
	raw, err := json.Marshal([]workspaceagent.SidecarMessage{{Role: "assistant", Text: "旧文字", Content: []contentv1.Part{}}})
	if err != nil {
		t.Fatal(err)
	}
	var messages []workspaceagent.SidecarMessage
	if err = json.Unmarshal(raw, &messages); err != nil {
		t.Fatal(err)
	}
	result, err := workspaceagent.SidecarRuntimeTranscript(messages)
	if err != nil || len(result) != 0 {
		t.Fatalf("empty body replayed stale text: %+v, %v", result, err)
	}
}
