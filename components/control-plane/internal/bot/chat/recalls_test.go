package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func recallFixtureTurn(id, emp string, at time.Time) workspaceagent.Turn {
	return workspaceagent.Turn{ID: id, ConversationID: "c", WorkspaceID: "ws", UserID: "owner", Text: "query-" + id, CreatedAt: at, Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_identity", ID: emp, Enabled: true}, {Kind: "skill", ID: "secret", Content: "secret-body"}}}}
}
func TestRecallMemoryPagesScanEmptyAndStableTimeID(t *testing.T) {
	r := chattest.NewMemoryRepository()
	now := time.Now().UTC()
	r.Conversations["c"] = workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws", ProjectID: "project", ThreadID: "thread"}
	for _, id := range []string{"a", "b", "c", "d"} {
		emp := "root"
		if id == "d" {
			emp = "other"
		}
		r.Turns[id] = recallFixtureTurn(id, emp, now)
	}
	r.Turns["foreign"] = workspaceagent.Turn{ID: "foreign", UserID: "other", ConversationID: "c", CreatedAt: now.Add(time.Hour)}
	q := api.RecallTurnQuery{WorkspaceID: "ws", EmployeeID: "root", Limit: 1}
	first, err := r.ListRecallTurns(t.Context(), "owner", q)
	if err != nil || len(first.Items) != 0 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("filtered page %+v %v", first, err)
	}
	q.Cursor = first.NextCursor
	got := []string{}
	for {
		page, err := r.ListRecallTurns(t.Context(), "owner", q)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range page.Items {
			got = append(got, v.TurnID)
			if v.ThreadID != "thread" || len(v.Sources) != 1 {
				t.Fatalf("unsafe projection %+v", v)
			}
		}
		if !page.HasMore {
			break
		}
		q.Cursor = page.NextCursor
	}
	if len(got) != 3 || got[0] != "c" || got[1] != "b" || got[2] != "a" {
		t.Fatalf("unstable pagination %v", got)
	}
	if _, err = r.ListRecallTurns(t.Context(), "owner", api.RecallTurnQuery{WorkspaceID: "ws", EmployeeID: "root", Cursor: "bad", Limit: 1}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestRecallMergeDoesNotSkipOtherStoreBehindFilteredBoundary(t *testing.T) {
	now := time.Now().UTC()
	v := func(id string, minutes int) api.RecallTurn {
		return api.RecallTurn{TurnID: id, CreatedAt: now.Add(time.Duration(minutes) * time.Minute)}
	}
	local := api.RecallTurnPage{Items: []api.RecallTurn{}, HasMore: true, NextCursor: workspaceagent.RecallCursor(v("local", 8))}
	hosted := api.RecallTurnPage{Items: []api.RecallTurn{v("new", 10), v("older", 5)}, HasMore: true, NextCursor: workspaceagent.RecallCursor(v("older", 5))}
	page, err := workspaceagent.MergeRecallPages(local, hosted, 2)
	if err != nil || len(page.Items) != 1 || page.Items[0].TurnID != "new" || page.NextCursor != local.NextCursor || !page.HasMore {
		t.Fatalf("unsafe merge %+v %v", page, err)
	}
}
func TestRecallLocalRPCPropagatesFailureAndCompleteQuery(t *testing.T) {
	q := api.RecallTurnQuery{WorkspaceID: "ws", EmployeeID: "root", Limit: 10}
	failed := false
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, request api.Request) (api.Response, error) {
		if failed {
			return api.Response{}, workspaceagent.ErrAgentServerUnavailable
		}
		var input api.RecallTurnQuery
		if owner != "owner" || request.Operation != api.OperationRecallTurnsList || json.Unmarshal(request.Value, &input) != nil || input != q {
			t.Fatalf("bad RPC %+v", request)
		}
		raw, _ := json.Marshal(api.RecallTurnPage{Items: []api.RecallTurn{}, HasMore: true, NextCursor: workspaceagent.RecallCursor(api.RecallTurn{TurnID: "last", CreatedAt: time.Now()})})
		return api.Response{Data: raw}, nil
	})})
	page, err := r.ListRecallTurns(t.Context(), "owner", q)
	if err != nil || len(page.Items) != 0 || !page.HasMore {
		t.Fatalf("empty scan %+v %v", page, err)
	}
	failed = true
	if _, err = r.ListRecallTurns(t.Context(), "owner", q); err == nil {
		t.Fatal("RPC failure became empty success")
	}
}

func TestRecallApplicationReopensOwnedConversationWithoutRuntime(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	repo.Conversations["c"] = workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws"}
	repo.Turns["a"] = recallFixtureTurn("a", "root", time.Now().UTC())
	turns, _ := workspaceagent.New(repo)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns})
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	q := api.RecallTurnQuery{WorkspaceID: "ws", EmployeeID: "root"}
	page, err := app.ListRecallTurns(t.Context(), principal, q)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("owned read %+v %v", page, err)
	}
	detail, err := app.RecallConversation(t.Context(), principal, "ws", "c")
	if err != nil || detail.Conversation.ID != "c" {
		t.Fatalf("owned detail %+v %v", detail, err)
	}
	foreign := principal
	foreign.SubjectID = "other"
	if _, err = app.RecallConversation(t.Context(), foreign, "ws", "c"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign detail %v", err)
	}
	for _, bad := range []iam.Principal{{}, {SubjectID: "owner", Status: iam.UserActive}, {SubjectID: "owner", Status: iam.UserSuspended, WorkspaceIDs: []string{"ws"}}} {
		if _, err = app.ListRecallTurns(t.Context(), bad, q); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatal(err)
		}
		if _, err = app.RecallConversation(t.Context(), bad, "ws", "c"); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatal(err)
		}
	}
	if _, err = (&workspaceagent.Application{}).ListRecallTurns(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
}

func TestListRecallTurnsStripsValidPageContext(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	repo.Conversations["c"] = workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws"}
	now := time.Now().UTC()
	valid := recallFixtureTurn("v", "root", now)
	valid.Text = "创建 skills 员工" + workspaceagent.AssistantPageContextStart + `{"title":"创建员工","page":{"pageId":"employees.create","resources":[]}}` + workspaceagent.AssistantPageContextEnd
	malformed := recallFixtureTurn("m", "root", now.Add(-time.Second))
	malformed.Text = "问题" + workspaceagent.AssistantPageContextStart + "{broken}" + workspaceagent.AssistantPageContextEnd
	repo.Turns["v"], repo.Turns["m"] = valid, malformed
	page, err := repo.ListRecallTurns(t.Context(), "owner", api.RecallTurnQuery{WorkspaceID: "ws", EmployeeID: "root", Limit: 10})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("list recalls: %+v %v", page, err)
	}
	if page.Items[0].Query != "创建 skills 员工" || page.Items[1].Query != malformed.Text {
		t.Fatalf("unexpected recall query cleanup: %+v", page.Items)
	}
}
