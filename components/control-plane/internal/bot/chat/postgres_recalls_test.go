package workspaceagent_test

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/google/uuid"
)

func TestPostgresRecallKeysetIncludesAcceptedTurnsAndAdvancesEmptyScan(t *testing.T) {
	repository, pool, workspace, user := newPostgresFixture(t, "recall-keyset")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, key := range []string{"one", "two", "three"} {
		accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: user, WorkspaceID: workspace, Text: "recall-" + key, IdempotencyKey: key, ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_identity", ID: "root", Enabled: true}, {Kind: "employee_experience", ID: "entry", Version: "2", Name: "old", Content: "frozen", Enabled: true}, {Kind: "skill", Content: "private"}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, accepted.Turn.ID)
	}
	now := time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_turns SET created_at=$1 WHERE user_id=$2`, now, user); err != nil {
		t.Fatal(err)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	other, _ := json.Marshal(workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_identity", ID: "other", Enabled: true}}})
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_turns SET instructions=$2 WHERE id=$1`, ids[0], other); err != nil {
		t.Fatal(err)
	}
	query := api.RecallTurnQuery{WorkspaceID: workspace, EmployeeID: "root", Limit: 1}
	first, err := repository.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(first.Items) != 0 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first filtered scan %+v %v", first, err)
	}
	query.Cursor = first.NextCursor
	second, err := repository.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(second.Items) != 1 || second.Items[0].TurnID != ids[1] || len(second.Items[0].Sources) != 2 {
		t.Fatalf("second scan %+v %v", second, err)
	}
	query.Cursor = second.NextCursor
	last, err := repository.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(last.Items) != 1 || last.Items[0].TurnID != ids[2] || last.HasMore {
		t.Fatalf("last scan %+v %v", last, err)
	}
	foreign, err := repository.ListRecallTurns(t.Context(), uuid.NewString(), api.RecallTurnQuery{WorkspaceID: workspace, EmployeeID: "root", Limit: 10})
	if err != nil || len(foreign.Items) != 0 {
		t.Fatalf("foreign owner read %+v %v", foreign, err)
	}
}

func TestPostgresRecallNanosecondCursorKeepsOlderSameMicrosecond(t *testing.T) {
	repository, pool, workspace, user := newPostgresFixture(t, "recall-nanosecond")
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: user, WorkspaceID: workspace, Text: "hosted", IdempotencyKey: "hosted", ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_identity", ID: "root", Enabled: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 10, 18, 1, 2, 3, 123456000, time.UTC)
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_turns SET created_at=$1 WHERE id=$2`, stamp, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	local := api.RecallTurn{WorkspaceID: workspace, TurnID: "0", CreatedAt: stamp.Add(789 * time.Nanosecond), Sources: []api.InstructionSource{{Kind: "employee_identity", ID: "root", Enabled: true}}}
	query := api.RecallTurnQuery{WorkspaceID: workspace, EmployeeID: "root", Limit: 1, Cursor: workspaceagent.RecallCursor(local)}
	hosted, err := repository.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(hosted.Items) != 1 || hosted.Items[0].TurnID != accepted.Turn.ID {
		t.Fatalf("same microsecond row lost %+v %v", hosted, err)
	}
	adapter := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: repository, Transport: localTransportFunc(func(_ context.Context, _ string, request api.Request) (api.Response, error) {
		var input api.RecallTurnQuery
		if err := json.Unmarshal(request.Value, &input); err != nil {
			return api.Response{}, err
		}
		items := []api.RecallTurn{}
		if input.Cursor == "" {
			items = append(items, local)
		}
		raw, err := json.Marshal(workspaceagent.RecallPageForTest(items, input))
		return api.Response{Data: raw}, err
	})})
	query.Cursor = ""
	first, err := adapter.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(first.Items) != 1 || first.Items[0].TurnID != local.TurnID || !first.HasMore {
		t.Fatalf("first merge %+v %v", first, err)
	}
	query.Cursor = first.NextCursor
	second, err := adapter.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(second.Items) != 1 || second.Items[0].TurnID != accepted.Turn.ID {
		t.Fatalf("merged cursor lost hosted row %+v %v", second, err)
	}
	query.Cursor = workspaceagent.RecallCursor(second.Items[0])
	last, err := repository.ListRecallTurns(t.Context(), user, query)
	if err != nil || len(last.Items) != 0 {
		t.Fatalf("hosted row repeated %+v %v", last, err)
	}
}
