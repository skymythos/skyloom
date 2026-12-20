package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type historyFixture struct {
	service         *workspaceagent.Service
	user, workspace string
	detail          workspaceagent.ConversationDetail
	calls           map[string]int
	failure         string
	offline         bool
}

func newHistoryFixture(t *testing.T) *historyFixture {
	t.Helper()
	pg, _, workspace, user := newPostgresFixture(t, "bounded-history")
	f := &historyFixture{user: user, workspace: workspace, calls: map[string]int{}}
	f.detail = workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "history-local", UserID: user, WorkspaceID: workspace, Type: workspaceagent.ConversationTypeAgentSession},
		Messages:     []workspaceagent.Message{{ID: "old-message", Role: "assistant", Text: "legacy text"}},
		History:      &api.HistoryMetadata{Version: 1, SnapshotCursor: 30, PageMessageIDs: []string{"old-message"}},
	}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localTransportFunc(f.call)})
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	f.service = service
	return f
}

func (f *historyFixture) call(_ context.Context, owner string, request api.Request) (api.Response, error) {
	f.calls[request.Operation]++
	if owner != f.user {
		return api.Response{Error: "forbidden"}, nil
	}
	if request.Operation == "locate" {
		return api.Response{Data: workspaceagent.EncodeConversation(f.detail.Conversation)}, nil
	}
	if f.offline {
		return api.Response{}, errors.New("offline")
	}
	if request.Operation == api.OperationDetailPage && f.failure != "" {
		return api.Response{Error: f.failure}, nil
	}
	if request.Operation == api.OperationEventHistory {
		data, err := json.Marshal(api.EventHistoryPage{Events: []api.Event{}, ThroughCursor: 30})
		return api.Response{Data: data}, err
	}
	data, err := json.Marshal(f.detail)
	return api.Response{Data: data}, err
}

func TestHistoryPageKeepsIncompleteLegacyContentAndOwnership(t *testing.T) {
	f := newHistoryFixture(t)
	got, err := f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{Limit: 50})
	if err != nil || got.History == nil || got.History.SnapshotCursor != 30 || got.Messages[0].Content != nil {
		t.Fatalf("incomplete page became authoritative text: %+v %v", got, err)
	}
	before := f.calls[api.OperationDetailPage]
	_, err = f.service.GetConversationPage(t.Context(), f.user, "foreign", f.detail.Conversation.ID, api.HistoryQuery{})
	if !errors.Is(err, workspaceagent.ErrNotFound) || f.calls[api.OperationDetailPage] != before {
		t.Fatalf("cross-workspace page reached runtime: %v", err)
	}
	_, err = f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{Before: &api.MessageCursor{ID: "", Ordinal: 3}})
	if !errors.Is(err, workspaceagent.ErrInvalid) || f.calls[api.OperationDetailPage] != before {
		t.Fatal("invalid cursor reached runtime", err)
	}
}

func TestHistoryPageLegacyFallbackRequiresLatestAndInvalidResponse(t *testing.T) {
	f := newHistoryFixture(t)
	f.failure, f.detail.History = "invalid", nil
	got, err := f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
	if err != nil || got.History != nil || len(got.Messages[0].Content) == 0 || f.calls["get"] != 1 {
		t.Fatalf("legacy default page: %+v %v calls=%v", got, err, f.calls)
	}
	_, err = f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{MessageID: "old-message"})
	if !errors.Is(err, workspaceagent.ErrInvalid) || f.calls["get"] != 1 {
		t.Fatal("location silently used full fallback", err)
	}
	_, err = f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{TurnID: "old-turn"})
	if !errors.Is(err, workspaceagent.ErrInvalid) || f.calls["get"] != 1 {
		t.Fatal("turn location silently used full fallback", err)
	}
	f.failure = "forbidden"
	_, err = f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
	if !errors.Is(err, workspaceagent.ErrForbidden) || f.calls["get"] != 1 {
		t.Fatal("permission failure fell back", err)
	}
	f.offline = true
	_, err = f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
	if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) || f.calls["get"] != 1 {
		t.Fatal("offline failure fell back", err)
	}
}

type legacyHistoryRepository struct {
	workspaceagent.Repository
	detail workspaceagent.ConversationDetail
}

func (r *legacyHistoryRepository) GetConversation(context.Context, string, string, string) (workspaceagent.ConversationDetail, error) {
	return r.detail, nil
}

func TestHistoryEventsLegacyPagingIsFilteredAndBoundedBySnapshot(t *testing.T) {
	repo := &legacyHistoryRepository{detail: workspaceagent.ConversationDetail{Events: []workspaceagent.Event{{Cursor: 4, TurnID: "b"}, {Cursor: 1, TurnID: "a"}, {Cursor: 3, TurnID: "a"}}}}
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	query := api.EventHistoryQuery{ThroughCursor: 4, Limit: 1, TurnIDs: []string{"a"}}
	page, err := service.GetConversationEventHistory(t.Context(), "u", "w", "c", query)
	if err != nil || len(page.Events) != 1 || page.Events[0].Cursor != 1 || !page.HasMore || page.NextCursor == nil || *page.NextCursor != 1 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	query.AfterCursor = *page.NextCursor
	page, err = service.GetConversationEventHistory(t.Context(), "u", "w", "c", query)
	if err != nil || len(page.Events) != 1 || page.Events[0].Cursor != 3 || page.HasMore || page.NextCursor != nil {
		t.Fatalf("last page: %+v %v", page, err)
	}
	query.TurnIDs = []string{}
	if _, err = service.GetConversationEventHistory(t.Context(), "u", "w", "c", query); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal("empty scope accepted", err)
	}
	query.TurnIDs, query.ThroughCursor = nil, 5
	if _, err = service.GetConversationEventHistory(t.Context(), "u", "w", "c", query); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("future snapshot accepted", err)
	}
}

func TestHistoryObservationsReuseUsageAuthorizationAndDoNotLeakSources(t *testing.T) {
	f := newHistoryFixture(t)
	records := []native.RuntimeUsageEvent{
		{SchemaVersion: 1, EventID: "skill-read", Kind: native.RuntimeUsageSkillRead, ID: "skill-a", Name: "Review", Version: "v1"},
		{SchemaVersion: 1, EventID: "skill-read", Kind: native.RuntimeUsageSkillRead, ID: "skill-a", Name: "Review", Version: "v1"},
		{SchemaVersion: 1, EventID: "start", Kind: native.RuntimeUsageMCPStart, ID: "skymythos-platform", Name: "Fusion", CallID: "one"},
		{SchemaVersion: 1, EventID: "end", Kind: native.RuntimeUsageMCPEnd, ID: "skymythos-platform", Name: "Fusion", CallID: "one"},
	}
	obs := &api.HistoryObservations{Version: 1, ContextUsage: &native.ContextUsage{}, Turns: []api.Turn{{ID: "turn-a", Status: "succeeded"}}}
	for i, record := range records {
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		obs.Events = append(obs.Events, api.Event{Cursor: uint64(i + 1), TurnID: "turn-a", Type: string(workspaceagent.EventRuntimeUsage), Data: data})
	}
	f.detail.HistoryObservations = obs
	resolver, releases := &runtimeSkillResolver{available: true}, &runtimeReleaseResolver{available: true}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: f.service, Instructions: resolver, Skills: releases})
	principal := iam.Principal{SubjectID: f.user, WorkspaceIDs: []string{f.workspace}}
	full := workspaceagent.ConversationDetail{Conversation: f.detail.Conversation}
	if err := workspaceagent.ConvertLocal(obs.Events, &full.Events); err != nil {
		t.Fatal(err)
	}
	if err := workspaceagent.ConvertLocal(obs.Turns, &full.Turns); err != nil {
		t.Fatal(err)
	}
	for _, visible := range []bool{true, false} {
		resolver.available = visible
		expected, err := app.RuntimeUsageForTest(t.Context(), principal, full)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := app.GetConversationPage(t.Context(), principal, f.workspace, f.detail.Conversation.ID, api.HistoryQuery{})
		if err != nil || !reflect.DeepEqual(expected, actual.RuntimeUsage) || actual.HistoryObservations != nil || actual.ContextUsage == nil {
			t.Fatalf("changed usage or leaked evidence: %+v want=%+v err=%v", actual, expected, err)
		}
		body, _ := json.Marshal(actual)
		var fields map[string]any
		if err = json.Unmarshal(body, &fields); err != nil {
			t.Fatal(err)
		}
		if _, leaked := fields["historyObservations"]; leaked {
			t.Fatal("internal observation sources escaped")
		}
	}
}
