package application

import (
	"context"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type hostedHistoryFixture struct {
	refs    []workspaceagent.HostedLearningReference
	details map[string]workspaceagent.ConversationDetail
}

func (f hostedHistoryFixture) ListConversations(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	return nil, nil
}

func (f hostedHistoryFixture) ListHostedLearningHistory(_ context.Context, _ iam.Principal, _, afterConversation, afterTurn string, limit int) ([]workspaceagent.HostedLearningReference, error) {
	result := []workspaceagent.HostedLearningReference{}
	for _, ref := range f.refs {
		if ref.ConversationID < afterConversation || ref.ConversationID == afterConversation && ref.TurnID < afterTurn {
			continue
		}
		result = append(result, ref)
		if len(result) == limit {
			break
		}
	}
	return result, nil
}

func (f hostedHistoryFixture) GetConversation(_ context.Context, _ iam.Principal, _, conversationID string) (workspaceagent.ConversationDetail, error) {
	detail, ok := f.details[conversationID]
	if !ok {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
	return detail, nil
}

func TestHostedHistoryAdvancesPastRevokedReferencesWithoutSkippingLaterTurns(t *testing.T) {
	t.Parallel()
	fixture := hostedHistoryFixture{details: map[string]workspaceagent.ConversationDetail{}}
	for _, conversationID := range []string{"a", "b", "c", "d", "e"} {
		fixture.refs = append(fixture.refs, workspaceagent.HostedLearningReference{WorkspaceID: "ws", UserID: "owner", ConversationID: conversationID, TurnID: "turn"})
	}
	fixture.details["d"] = workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "d", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAssistantChat}, Turns: []workspaceagent.Turn{{ID: "turn", Status: workspaceagent.TurnSucceeded}}}
	fixture.details["e"] = workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "e", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAssistantChat}, Turns: []workspaceagent.Turn{{ID: "turn", Status: workspaceagent.TurnSucceeded}}}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	sources := employeeLearningSources{chat: fixture}
	first, err := sources.HistoricalSources(t.Context(), p, "root", "ws", "", "", 1)
	if err != nil || len(first.Items) != 0 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("revoked first page = %+v, err = %v", first, err)
	}
	second, err := sources.HistoricalSources(t.Context(), p, "root", "ws", "", first.NextCursor, 1)
	if err != nil || len(second.Items) != 1 || second.Items[0].Source.ConversationID != "d" {
		t.Fatalf("later visible source was skipped: %+v, err = %v", second, err)
	}
}

func TestHostedHistoryDoesNotJumpOverPendingHostedRowsForTaskSource(t *testing.T) {
	t.Parallel()
	fixture := hostedHistoryFixture{details: map[string]workspaceagent.ConversationDetail{}}
	for _, conversationID := range []string{"a", "b", "c", "d"} {
		fixture.refs = append(fixture.refs, workspaceagent.HostedLearningReference{WorkspaceID: "ws", UserID: "owner", ConversationID: conversationID, TurnID: "turn"})
		fixture.details[conversationID] = workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: conversationID, UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAssistantChat}, Turns: []workspaceagent.Turn{{ID: "turn", Status: workspaceagent.TurnSucceeded}}}
	}
	task := taskcontract.Snapshot{TaskID: "task", CreatedByUserID: "owner", WorkspaceID: "ws", Status: taskcontract.TaskCompleted, WorkNodes: []taskcontract.StageSnapshot{{ID: "verify", Status: taskcontract.StageCompleted, Attempt: 1, Generation: 1}}}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	sources := employeeLearningSources{chat: fixture, tasks: taskLearningReaderFixture{task}, employees: rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}}
	cursor := ""
	seen := []string{}
	for page := 0; page < 8; page++ {
		result, err := sources.HistoricalSources(t.Context(), p, "root", "ws", "", cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range result.Items {
			seen = append(seen, item.Source.ConversationID)
		}
		if !result.HasMore {
			break
		}
		if result.NextCursor <= cursor {
			t.Fatalf("history cursor did not advance: old=%q next=%q", cursor, result.NextCursor)
		}
		cursor = result.NextCursor
	}
	if len(seen) != 5 || seen[0] != "a" || seen[1] != "b" || seen[2] != "c" || seen[3] != "d" || seen[4] != "task:task" {
		t.Fatalf("mixed source order skipped or duplicated: %v", seen)
	}
}

func TestHostedHistoryPagesPastPublicConversationLimit(t *testing.T) {
	t.Parallel()
	fixture := hostedHistoryFixture{details: map[string]workspaceagent.ConversationDetail{}}
	for _, conversationID := range []string{"a", "b"} {
		fixture.refs = append(fixture.refs, workspaceagent.HostedLearningReference{WorkspaceID: "ws", UserID: "owner", ConversationID: conversationID, TurnID: "turn"})
		fixture.details[conversationID] = workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: conversationID, UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAssistantChat}, Turns: []workspaceagent.Turn{{ID: "turn", Status: workspaceagent.TurnSucceeded}}}
	}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	sources := employeeLearningSources{chat: fixture}
	first, err := sources.HistoricalSources(t.Context(), p, "root", "ws", "", "", 1)
	if err != nil || len(first.Items) != 1 || !first.HasMore || first.Items[0].EmployeeID != "root" || first.Items[0].Source.ConversationID != "a" {
		t.Fatalf("first page = %+v, err = %v", first, err)
	}
	second, err := sources.HistoricalSources(t.Context(), p, "root", "ws", "", first.NextCursor, 1)
	if err != nil || len(second.Items) != 1 || second.Items[0].Source.ConversationID != "b" {
		t.Fatalf("second page = %+v, err = %v", second, err)
	}
}
