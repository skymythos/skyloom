package workspaceagent_test

import (
	"errors"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHistoryApplicationKeepsAccessFailuresAndFixedEventBoundary(t *testing.T) {
	f := newHistoryFixture(t)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: f.service})
	principal := iam.Principal{SubjectID: f.user, WorkspaceIDs: []string{f.workspace}}
	page, err := app.GetConversationEventHistory(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.EventHistoryQuery{ThroughCursor: 30})
	if err != nil || page.ThroughCursor != 30 || f.calls[api.OperationEventHistory] != 1 {
		t.Fatalf("event page did not retain boundary: %+v %v", page, err)
	}
	before := f.calls[api.OperationEventHistory]
	if _, err = app.GetConversationEventHistory(t.Context(), principal, "foreign", f.detail.Conversation.ID, api.EventHistoryQuery{}); !errors.Is(err, workspaceagent.ErrForbidden) || f.calls[api.OperationEventHistory] != before {
		t.Fatal("foreign workspace reached event transport", err)
	}
	if _, err = app.GetConversationPage(t.Context(), iam.Principal{}, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("anonymous page accepted", err)
	}
	if _, err = app.GetConversationEventHistory(t.Context(), iam.Principal{}, f.workspace, f.detail.Conversation.ID, api.EventHistoryQuery{}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("anonymous event access accepted", err)
	}
	if _, err = f.service.GetConversationEventHistory(t.Context(), f.user, "foreign", f.detail.Conversation.ID, api.EventHistoryQuery{}); !errors.Is(err, workspaceagent.ErrNotFound) || f.calls[api.OperationEventHistory] != before {
		t.Fatal("binding mismatch reached event transport", err)
	}
	f.offline = true
	if _, err = app.GetConversationEventHistory(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.EventHistoryQuery{ThroughCursor: 30}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatal("event transport failure hidden", err)
	}
	if _, err = app.GetConversationPage(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatal("page transport failure hidden", err)
	}
}

func TestHistoryApplicationKeepsUnknownAndCompleteUsageDistinct(t *testing.T) {
	f := newHistoryFixture(t)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: f.service})
	principal := iam.Principal{SubjectID: f.user, WorkspaceIDs: []string{f.workspace}}
	incomplete, err := app.GetConversationPage(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
	if err != nil || incomplete.RuntimeUsage != nil {
		t.Fatal("missing observation evidence became known empty usage", err)
	}
	f.detail.History.EventsComplete = true
	expected, err := app.RuntimeUsageForTest(t.Context(), principal, f.detail)
	if err != nil {
		t.Fatal(err)
	}
	complete, err := app.GetConversationPage(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
	if err != nil || !reflect.DeepEqual(complete.RuntimeUsage, expected) {
		t.Fatalf("complete usage changed: %+v expected=%+v err=%v", complete.RuntimeUsage, expected, err)
	}
	f.detail.HistoryObservations = &api.HistoryObservations{Version: 2}
	if _, err = app.GetConversationPage(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal("unknown internal evidence version accepted", err)
	}
}

func TestHistoryOldRepositoryRetainsCompleteDetailContract(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Messages: []workspaceagent.Message{{ID: "m", Role: "assistant", Text: "legacy"}}, Events: []workspaceagent.Event{}}
	service, err := workspaceagent.New(&legacyHistoryRepository{detail: detail})
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.GetConversationPage(t.Context(), "u", "w", "c", api.HistoryQuery{})
	if err != nil || page.History != nil || len(page.Messages[0].Content) == 0 {
		t.Fatalf("old repository did not retain complete semantics: %+v %v", page, err)
	}
	events, err := service.GetConversationEventHistory(t.Context(), "u", "w", "c", api.EventHistoryQuery{})
	if err != nil || events.Events == nil || events.HasMore {
		t.Fatalf("empty old event snapshot: %+v %v", events, err)
	}
	if _, err = service.GetConversationEventHistory(t.Context(), "u", "w", "c", api.EventHistoryQuery{ThroughCursor: 1}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("future cursor accepted against empty history", err)
	}
}

func TestHistoryRejectsInvalidSelectorsBeforeAccess(t *testing.T) {
	for _, query := range []api.HistoryQuery{{Limit: 201}, {Limit: -1}, {MessageID: "bad\n"}, {TurnID: "bad\n"}, {Before: &api.MessageCursor{Ordinal: -1, ID: "m"}}} {
		if workspaceagent.ValidHistoryQuery(query) {
			t.Fatalf("accepted invalid selector: %+v", query)
		}
	}
	for _, query := range []api.EventHistoryQuery{{AfterCursor: 2, ThroughCursor: 1}, {Limit: 257}, {TurnIDs: []string{"one", "one"}}, {TurnIDs: []string{"bad\n"}}} {
		if workspaceagent.ValidEventHistoryQuery(query) {
			t.Fatalf("accepted invalid event scope: %+v", query)
		}
	}
}
