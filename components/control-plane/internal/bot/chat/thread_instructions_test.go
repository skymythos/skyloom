package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadInstructionPreviewUsesCreationSnapshotAfterProjectChanges(t *testing.T) {
	f := newThreadToolFixture(t)
	for range 2 {
		snapshot, err := f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "thread-a", "project-a")
		if err != nil {
			t.Fatal(err)
		}
		text := workspaceagent.InstructionPrompt(snapshot)
		if !strings.Contains(text, "冻结旧规则") || strings.Contains(text, "新项目规则") || !strings.Contains(text, "个人设置") {
			t.Fatal(text)
		}
		f.repo.project.Instructions = "新项目规则再次变化"
		f.repo.project.Revision++
	}
	snapshot, err := f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "main", "project-a")
	if err != nil || !strings.Contains(workspaceagent.InstructionPrompt(snapshot), f.repo.project.Instructions) {
		t.Fatalf("main preview=%+v, %v", snapshot, err)
	}
	if _, err = f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "thread-a", "another-project"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("project override: %v", err)
	}
	f.repo.thread.Context.Project.UserID = "someone-else"
	if _, err = f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "thread-a", "project-a"); err == nil {
		t.Fatal("foreign snapshot accepted")
	}
}

func TestProjectThreadToolsExcludeRepositoryGroupsChildrenAndSharedContexts(t *testing.T) {
	for _, scenario := range []struct {
		name, wantPrompt string
	}{
		{"repository", workspaceagent.ProjectNonCoordinatorRolePrompt},
		{"child", workspaceagent.ProjectExecutionThreadRolePrompt},
		{"unbound-main", workspaceagent.ProjectNonCoordinatorRolePrompt},
		{"shared", ""},
		{"foreign-user", ""},
		{"foreign-workspace", ""},
		{"new-conversation", ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newThreadToolFixture(t)
			switch scenario.name {
			case "repository":
				f.repo.project.Kind = "repository"
			case "child":
				f.turn.ConversationID = "thread-a"
			case "unbound-main":
				f.repo.project.MainConversationID = ""
			case "shared":
				f.turn.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID
			case "foreign-user":
				f.turn.UserID = "someone-else"
			case "foreign-workspace":
				f.turn.WorkspaceID = "another-workspace"
			case "new-conversation":
				f.turn.ConversationID = ""
			}
			tools, prompt, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
			if err == nil && len(tools) != 0 {
				t.Fatalf("unexpected tools: %s", scenario.name)
			}
			if scenario.wantPrompt != "" && (err != nil || prompt != scenario.wantPrompt) {
				t.Fatalf("scenario %s prompt=%q err=%v want=%q", scenario.name, prompt, err, scenario.wantPrompt)
			}
		})
	}
	f := newThreadToolFixture(t)
	snapshot, err := f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "main", "project-a")
	if err != nil || len(snapshot.Sources) != 2 {
		t.Fatalf("project sources=%+v, %v", snapshot, err)
	}
	f.repo.project.Kind = "repository"
	snapshot, err = f.app.PreviewInstructions(t.Context(), f.principal, "workspace-a", "main", "project-a")
	if err != nil || len(snapshot.Sources) != 2 || snapshot.Sources[1].Kind != "project" || snapshot.Sources[1].Content != f.repo.project.Instructions {
		t.Fatalf("repository sources=%+v, %v", snapshot, err)
	}
}

func TestProjectThreadGetReturnsBoundedRealMessagesAndSeparateReview(t *testing.T) {
	f := newThreadToolFixture(t)
	for index := range 14 {
		id := string(rune('a' + index))
		at := time.Unix(int64(index), 0)
		f.repo.Messages[id] = workspaceagent.Message{ID: id, TurnID: "child-turn", ConversationID: "thread-a", Role: "assistant", Text: strings.Repeat("文", 2400), DeliveredAt: &at}
	}
	f.repo.Turns["child-turn"] = workspaceagent.Turn{ID: "child-turn", ConversationID: "thread-a", Status: workspaceagent.TurnSucceeded}
	raw, err := f.call(t, "project_thread_get__v1", `{"threadId":"thread-a"}`, "get")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Thread            api.Thread
		Messages          []struct{ ID, Role, Text string }
		Turns             []struct{ ID, Status, FailureCode string }
		MessagesTruncated bool
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Messages) != 12 || len(result.Turns) != 1 || !result.MessagesTruncated {
		t.Fatalf("get=%s", raw)
	}
	if !utf8.ValidString(result.Messages[0].Text) || !strings.Contains(result.Messages[0].Text, "截断") || result.Thread.ReviewStatus != api.ThreadReviewPending {
		t.Fatal("completion changed review or truncation split UTF-8")
	}
	if _, err = f.call(t, "project_thread_review__v1", `{"threadId":"thread-a","status":"accepted","note":"已核对测试与产物","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`, "review"); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var review api.ThreadReview
	_ = json.Unmarshal(request.Value, &review)
	if request.Operation != "project.thread.review" || review.Status != api.ThreadReviewAccepted || review.ExpectedRevision != 1 || review.Note != "已核对测试与产物" {
		t.Fatalf("review=%+v %+v", request, review)
	}
}

func TestProjectThreadSubmissionUsesChildConfigurationAndHidesSource(t *testing.T) {
	f := newThreadToolFixture(t)
	child, _ := f.repo.GetConversationBinding(t.Context(), "user-a", "thread-a")
	f.turn.Model.GatewayID = ""
	request, err := workspaceagent.ProjectThreadSubmission(f.turn, child, f.repo.thread, "key", "work")
	if err != nil || request.WorkMode != workspaceagent.WorkModeDefault || request.ModelRef != nil || request.ThreadSourceTurnID != f.turn.ID || request.EmployeeID != "" || request.ActionMode != "" {
		t.Fatalf("submission=%+v %v", request, err)
	}
	data, _ := json.Marshal(request)
	if strings.Contains(string(data), "threadSourceTurnId") || strings.Contains(string(data), f.turn.ID) {
		t.Fatal("trusted source exposed as public request input")
	}
	child.RuntimeID = ""
	if _, err = workspaceagent.ProjectThreadSubmission(f.turn, child, f.repo.thread, "key", "work"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("missing child runtime allowed: %v", err)
	}
}

func TestProjectThreadToolRevalidatesScopeAndEnforcesSchema(t *testing.T) {
	f := newThreadToolFixture(t)
	tools, _, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
	if err != nil {
		t.Fatal(err)
	}
	tool := localTool(tools, "project_thread_create__v1")
	call := agentruntime.RuntimeToolCall{WorkspaceID: f.turn.WorkspaceID, TurnID: f.turn.ID, Name: "project_thread_create__v1", SourceCallID: "call", Arguments: json.RawMessage(`{"title":"a","objective":"b"}`)}
	call.TurnID = "foreign-turn"
	if _, err = tool.Execute(t.Context(), call); err == nil {
		t.Fatal("foreign turn accepted")
	}
	call.TurnID = f.turn.ID
	for _, input := range []string{`{"title":"a","objective":"b","workspaceId":"other"}`, `{"title":"a","objective":"b","repositories":["r","r"]}`, `{"title":"a","objective":"b","userId":"other"}`} {
		call.Arguments = json.RawMessage(input)
		if _, err = tool.Execute(t.Context(), call); err == nil {
			t.Fatalf("bad schema accepted %s", input)
		}
	}
	call.Arguments = json.RawMessage(`{"title":"a","objective":"b"}`)
	f.repo.project.MainConversationID = "someone-else"
	if _, err = tool.Execute(t.Context(), call); err == nil {
		t.Fatal("captured main binding became stale authority")
	}
}

func TestThreadInstructionLookupOnlyFallsBackForNewConversations(t *testing.T) {
	f := newThreadToolFixture(t)
	for _, id := range []string{"", "unpersisted-conversation", "main"} {
		project, err := f.app.InstructionProjectForTest(t.Context(), f.principal, "workspace-a", "project-a", id)
		if err != nil || project.Instructions != f.repo.project.Instructions {
			t.Fatalf("%q project=%+v %v", id, project, err)
		}
	}
	unavailable := errors.New("binding authority unavailable")
	f.repo.bindingFailure = unavailable
	before := len(f.repo.requests)
	if _, err := f.app.InstructionProjectForTest(t.Context(), f.principal, "workspace-a", "project-a", "thread-a"); !errors.Is(err, unavailable) || len(f.repo.requests) != before {
		t.Fatalf("failed binding fell back to current project: %v", err)
	}
	f.repo.bindingFailure = nil
	binding := f.repo.Conversations["thread-a"]
	binding.ThreadID = "another-thread"
	f.repo.Conversations["thread-a"] = binding
	if _, err := f.app.InstructionProjectForTest(t.Context(), f.principal, "workspace-a", "project-a", "thread-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign Thread binding: %v", err)
	}
	binding.ThreadID, binding.WorkspaceID = binding.ID, "foreign-workspace"
	f.repo.Conversations["thread-a"] = binding
	if _, err := f.app.InstructionProjectForTest(t.Context(), f.principal, "workspace-a", "project-a", "thread-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign workspace binding: %v", err)
	}
}

func TestProjectThreadQueriesRejectUnavailableAndMismatchedSnapshots(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.response["project.thread.list"] = json.RawMessage(`{`)
	if _, err := f.call(t, "project_thread_list__v1", `{}`, "list"); err == nil {
		t.Fatal("malformed list accepted")
	}
	binding := f.repo.Conversations["thread-a"]
	binding.ParentConversationID = "another-main"
	f.repo.Conversations["thread-a"] = binding
	if _, err := f.call(t, "project_thread_get__v1", `{"threadId":"thread-a"}`, "get"); err == nil {
		t.Fatal("mismatched child conversation accepted")
	}
	delete(f.repo.Conversations, "thread-a")
	if _, err := f.call(t, "project_thread_get__v1", `{"threadId":"thread-a"}`, "get"); err == nil {
		t.Fatal("missing child conversation returned as empty detail")
	}
	f.repo.failure = errors.New("project authority unavailable")
	if _, err := f.app.LoadProjectThreadForTest(t.Context(), f.principal, "workspace-a", "project-a", "thread-a"); err == nil {
		t.Fatal("failed authority returned a frozen snapshot")
	}
}

func TestThreadPrivateSourceDoesNotCrossPlainSubmit(t *testing.T) {
	ctx := workspaceagent.WithThreadSource(context.Background(), "trusted-main-turn")
	if workspaceagent.ThreadSourceTurnID(ctx) != "trusted-main-turn" || workspaceagent.ThreadSourceTurnID(context.Background()) != "" {
		t.Fatal("source context lost or leaked")
	}
	plain := workspaceagent.WithThreadSource(ctx, "")
	if workspaceagent.ThreadSourceTurnID(plain) != "" {
		t.Fatal("new public turn inherited a supervisor source")
	}
	f := newThreadToolFixture(t)
	f.repo.response["project.thread.get"] = json.RawMessage(`{`)
	if _, err := f.app.LoadProjectThreadForTest(t.Context(), f.principal, "workspace-a", "project-a", "thread-a"); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("malformed upstream: %v", err)
	}
}
