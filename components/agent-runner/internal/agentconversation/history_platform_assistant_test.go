package agentconversation

import (
	"errors"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHistoryPlatformAssistantSurvivesPagingAndMergesUsage(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("builtin-history")
	q.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "employee_assignment", ID: api.PlatformAssistantEmployeeID, Name: "平台助手", Version: "1", Enabled: true, Content: "private-builtin-prompt"}, {Kind: "personal", Content: "private-personal"}}}
	if _, _, err := s.Accept(t.Context(), q, "builtin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE turns SET status='succeeded',document=json_set(document,'$.status','succeeded') WHERE id=?`, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	seedHistoryMessages(t, s, q, 120)
	for _, query := range []api.HistoryQuery{{}, {MessageID: "history-020"}, {}} {
		page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query)
		if err != nil {
			t.Fatal(err)
		}
		assertBuiltinHistory(t, page.HistoryObservations, q.Turn.ID, "succeeded")
	}
	appendHistoryObservationEvents(t, s, q, []api.Event{{Type: native.RuntimeUsageEventType, Data: encode(native.RuntimeUsageEvent{SchemaVersion: 1, EventID: "usage", Kind: native.RuntimeUsageSkillRead, ID: "skill"})}})
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	assertBuiltinHistory(t, page.HistoryObservations, q.Turn.ID, "succeeded")
	if len(page.HistoryObservations.Turns) != 1 {
		t.Fatal("usage and builtin duplicated the same turn")
	}
}

func assertBuiltinHistory(t *testing.T, observations *api.HistoryObservations, id, status string) {
	t.Helper()
	if observations == nil {
		t.Fatal("missing observations")
	}
	count := 0
	for _, turn := range observations.Turns {
		if turn.ID != id {
			continue
		}
		count++
		source, ok := api.PlatformAssistantAssignment(turn.Instructions)
		if !ok || source.Content != "" || len(source.Files) != 0 || turn.Status != status || turn.CreatedAt.IsZero() {
			t.Fatalf("invalid builtin observation: %+v", turn)
		}
	}
	if count != 1 {
		t.Fatalf("builtin count=%d", count)
	}
	for _, secret := range []string{"private-builtin-prompt", "private-personal"} {
		if strings.Contains(string(encode(observations)), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
}

func TestHistoryPlatformAssistantSelectsLatestTrustedScopedTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("builtin-latest")
	q.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "employee_assignment", ID: api.PlatformAssistantEmployeeID, Name: "平台助手", Version: "1", Enabled: true}}}
	if _, _, err := s.Accept(t.Context(), q, "builtin"); err != nil {
		t.Fatal(err)
	}
	insert := func(id, status, user, workspace string, ordinal int, source api.InstructionSource) {
		t.Helper()
		turn := q.Turn
		turn.ID, turn.Status, turn.UserID, turn.WorkspaceID = id, status, user, workspace
		turn.CreatedAt = q.Turn.CreatedAt.Add(time.Duration(ordinal) * time.Second)
		turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{source}}
		if _, err := s.db.Exec(`INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, id, q.Conversation.ID, encode(turn), status, ordinal); err != nil {
			t.Fatal(err)
		}
	}
	valid := q.Turn.Instructions.Sources[0]
	insert("old-failed", "failed", "owner", "workspace", 2, valid)
	insert("new-success", "succeeded", "owner", "workspace", 3, valid)
	insert("foreign-owner", "succeeded", "other", "workspace", 4, valid)
	insert("foreign-workspace", "succeeded", "owner", "other", 5, valid)
	ordinary := valid
	ordinary.ID = "employee-other"
	insert("same-name", "succeeded", "owner", "workspace", 6, ordinary)
	page, err := s.DetailPage(t.Context(), "workspace", q.Conversation.ID, api.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	assertBuiltinHistory(t, page.HistoryObservations, "new-success", "succeeded")
	insert("new-running", "running", "owner", "workspace", 7, valid)
	page, err = s.DetailPage(t.Context(), "workspace", q.Conversation.ID, api.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	assertBuiltinHistory(t, page.HistoryObservations, "new-running", "running")
	if _, err = s.DetailPage(t.Context(), "other", q.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign workspace: %v", err)
	}
	other := fixture("other-conversation")
	if _, _, err = s.Accept(t.Context(), other, "other"); err != nil {
		t.Fatal(err)
	}
	page, err = s.DetailPage(t.Context(), "workspace", other.Conversation.ID, api.HistoryQuery{})
	if err != nil || len(page.HistoryObservations.Turns) != 0 {
		t.Fatalf("cross-conversation builtin: %+v %v", page.HistoryObservations, err)
	}
}
