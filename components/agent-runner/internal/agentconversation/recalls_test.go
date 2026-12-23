package agentconversation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func recallFixture(id string) api.Accept {
	value := fixture(id)
	value.Conversation.RuntimeID = "pi"
	value.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{
		{Kind: "employee_identity", ID: "employee", Version: "1", Content: "员工身份", Enabled: true},
		{Kind: "employee_experience", ID: "experience", Content: "经验", Enabled: true},
		{Kind: "group_employee_experience", ID: "group-exp", Content: "群经验", Enabled: true},
		{Kind: "group_context_binding", ID: "binding", Version: "3", Name: "secret-name", Content: "secret-binding", Enabled: true},
		{Kind: "skill", ID: "secret-skill", Content: "secret-skill-content"},
		{Kind: "project", ID: "secret-project", Content: "secret-project-content"},
	}}
	value.Turn.PersonalMemorySnapshotID = "snapshot-" + id
	value.Turn.PersonalMemorySnapshotSHA256 = "sha-" + id
	value.Turn.Model = []byte(`{"apiKey":"secret-api-key"}`)
	return value
}

func acceptRecallFixture(t *testing.T, store *Store, value api.Accept) {
	t.Helper()
	if _, _, err := store.Accept(t.Context(), value, value.Turn.ID); err != nil {
		t.Fatal(err)
	}
}

func recallPage(t *testing.T, store *Store, cursor string, limit int) api.RecallTurnPage {
	t.Helper()
	page, err := store.ListRecallTurns(t.Context(), api.RecallTurnQuery{WorkspaceID: "workspace", EmployeeID: "employee", Cursor: cursor, Limit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// 重启后读取同一 Turn 的原始消息和冻结快照，包含 running Pi 主会话及 queued 项目 Thread。
func TestRecallTurnsPersistMainAndProjectThread(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	main := recallFixture("main")
	main.Turn.Text = "不能取此执行替代文本"
	acceptRecallFixture(t, store, main)
	if err := store.Start(t.Context(), "workspace", "main", main.Turn.ID); err != nil {
		t.Fatal(err)
	}
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "recall-thread"))
	child := threadAcceptance(t, store, thread, "turn")
	child.Turn.Instructions = main.Turn.Instructions
	acceptRecallFixture(t, store, child)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	page := recallPage(t, reopened, "", 20)
	if len(page.Items) != 2 {
		t.Fatalf("page=%+v", page)
	}
	found := map[string]api.RecallTurn{}
	for _, item := range page.Items {
		found[item.TurnID] = item
	}
	got := found[main.Turn.ID]
	if got.Query != main.Message.Text || !got.CreatedAt.Equal(main.Turn.CreatedAt) || got.PersonalMemorySnapshotID != main.Turn.PersonalMemorySnapshotID || got.PersonalMemorySnapshotSHA256 != main.Turn.PersonalMemorySnapshotSHA256 {
		t.Fatalf("main=%+v", got)
	}
	if found[child.Turn.ID].ThreadID != thread.ID || found[child.Turn.ID].ProjectID != project.ID {
		t.Fatalf("thread=%+v", found[child.Turn.ID])
	}
	payload := string(encode(page))
	if strings.Contains(payload, "secret-") || len(got.Sources) != 4 {
		t.Fatalf("unsafe payload: %s", payload)
	}
	got.Sources[0].Content = "mutated"
	if recallPage(t, reopened, "", 20).Items[1].Sources[0].Content == "mutated" {
		t.Fatal("returned sources alias stored data")
	}
}

// 权限过滤后的空页必须保持续页位置，同时间戳按 Turn ID 排序且无遗漏。
func TestRecallTurnsBoundedFilteredPagesAndScope(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	stamp := time.Date(2026, 10, 18, 1, 2, 3, 0, time.UTC)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		value := recallFixture(id)
		value.Turn.CreatedAt = stamp
		switch id {
		case "e":
			value.Turn.Instructions = nil
		case "d":
			value.Turn.Instructions.Sources[0].Enabled = false
		case "c":
			value.Turn.Instructions.Sources[0].ID = "other-employee"
		}
		acceptRecallFixture(t, store, value)
	}
	first := recallPage(t, store, "", 2)
	if len(first.Items) != 0 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first=%+v", first)
	}
	second := recallPage(t, store, first.NextCursor, 2)
	if len(second.Items) != 1 || second.Items[0].TurnID != "b-turn" || !second.HasMore {
		t.Fatalf("second=%+v", second)
	}
	third := recallPage(t, store, second.NextCursor, 2)
	if len(third.Items) != 1 || third.Items[0].TurnID != "a-turn" || third.HasMore || third.NextCursor != "" {
		t.Fatalf("third=%+v", third)
	}
	foreign := recallFixture("foreign")
	foreign.Turn.CreatedAt = stamp.Add(time.Second)
	foreign.Conversation.WorkspaceID, foreign.Turn.WorkspaceID = "another", "another"
	acceptRecallFixture(t, store, foreign)
	page, err := store.ListRecallTurns(t.Context(), api.RecallTurnQuery{WorkspaceID: "another", EmployeeID: "employee", Cursor: first.NextCursor})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("cross scope cursor=%+v %v", page, err)
	}
	page, err = store.ListRecallTurns(t.Context(), api.RecallTurnQuery{WorkspaceID: "another", EmployeeID: "employee"})
	if err != nil || len(page.Items) != 1 || page.Items[0].TurnID != foreign.Turn.ID {
		t.Fatalf("foreign workspace=%+v %v", page, err)
	}
	if _, err = Open(store.root, "different-owner"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign owner=%v", err)
	}
}

func TestRecallTurnsDeletedPreviewAndForeignOwner(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	value := recallFixture("deleted")
	acceptRecallFixture(t, store, value)
	if err := store.FailInterrupted(t.Context(), "workspace", "deleted", value.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "workspace", "deleted"); err != nil {
		t.Fatal(err)
	}
	preview := recallFixture("preview").Conversation
	preview.EnvironmentGeneration = 7
	if _, err := store.Prepare(t.Context(), preview); err != nil {
		t.Fatal(err)
	}
	foreign := recallFixture("foreign-owner")
	acceptRecallFixture(t, store, foreign)
	foreign.Conversation.UserID = "other"
	if _, err := store.db.Exec(`UPDATE conversations SET document=? WHERE id=?`, encode(foreign.Conversation), foreign.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if page := recallPage(t, store, "", 20); len(page.Items) != 0 {
		t.Fatalf("excluded history=%+v", page)
	}
}

func TestRecallTurnsNanosecondsOffsetsAndLimits(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	base := time.Date(2026, 10, 18, 1, 2, 3, 0, time.UTC)
	for index := range 22 {
		value := recallFixture(fmt.Sprintf("turn-%02d", index))
		value.Turn.CreatedAt = base.Add(time.Duration(index) * time.Nanosecond).In(time.FixedZone("east", 8*3600))
		acceptRecallFixture(t, store, value)
	}
	first := recallPage(t, store, "", 0)
	if len(first.Items) != 10 || first.Items[0].TurnID != "turn-21-turn" || !first.HasMore {
		t.Fatalf("default=%+v", first)
	}
	second := recallPage(t, store, first.NextCursor, 20)
	if len(second.Items) != 12 || second.Items[0].TurnID != "turn-11-turn" || second.HasMore {
		t.Fatalf("second=%+v", second)
	}
	for _, query := range []api.RecallTurnQuery{{EmployeeID: "employee"}, {WorkspaceID: "workspace"}, {WorkspaceID: "workspace", EmployeeID: "employee", Cursor: "garbage"}, {WorkspaceID: "workspace", EmployeeID: "employee", Limit: 21}, {WorkspaceID: "workspace", EmployeeID: "employee", Limit: -1}} {
		if _, err := store.ListRecallTurns(t.Context(), query); !errors.Is(err, ErrInvalid) {
			t.Fatalf("query=%+v err=%v", query, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListRecallTurns(t.Context(), api.RecallTurnQuery{WorkspaceID: "workspace", EmployeeID: "employee"}); err == nil {
		t.Fatal("closed database masked as empty page")
	}
}

func TestRecallTurnsRPC(t *testing.T) {
	t.Parallel()
	fixture := openProjectGRPCFixture(t, newProjectBarrierExecutor())
	acceptRecallFixture(t, fixture.store, recallFixture("rpc-recall"))
	request := api.Request{Operation: api.OperationRecallTurnsList, WorkspaceID: "workspace", Value: encode(api.RecallTurnQuery{WorkspaceID: "workspace", EmployeeID: "employee"})}
	var page api.RecallTurnPage
	fixture.call(t, request, &page)
	if len(page.Items) != 1 {
		t.Fatalf("RPC page=%+v", page)
	}
	request.Value = encode(api.RecallTurnQuery{WorkspaceID: "other", EmployeeID: "employee"})
	response, err := api.Call(fixture.ctx, fixture.client, request)
	if err != nil || response.Error != "invalid" {
		t.Fatalf("mismatch=%+v %v", response, err)
	}
	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("x-fusion-user-id", "foreign", "x-fusion-runtime-generation", "7"))
	if _, err = api.Call(ctx, fixture.client, request); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unauthorized=%v", err)
	}
}
