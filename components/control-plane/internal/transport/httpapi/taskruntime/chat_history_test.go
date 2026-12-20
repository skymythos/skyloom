package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type historyHTTPStub struct {
	chatFilesStub
	page   api.HistoryQuery
	events api.EventHistoryQuery
	calls  int
	err    error
}

func (s *historyHTTPStub) GetConversationPage(_ context.Context, p iam.Principal, workspace, id string, query api.HistoryQuery) (chat.ConversationDetail, error) {
	s.calls++
	s.page = query
	if p.SubjectID != "user-1" || workspace != "w" || id != "c" {
		return chat.ConversationDetail{}, chat.ErrForbidden
	}
	return chat.ConversationDetail{History: &api.HistoryMetadata{Version: 1, SnapshotCursor: 100, PageMessageIDs: []string{"message"}}, Messages: []chat.Message{{ID: "message"}}}, s.err
}

func (s *historyHTTPStub) GetConversationEventHistory(_ context.Context, p iam.Principal, workspace, id string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	s.calls++
	s.events = query
	if p.SubjectID != "user-1" || workspace != "w" || id != "c" {
		return api.EventHistoryPage{}, chat.ErrForbidden
	}
	return api.EventHistoryPage{Events: []api.Event{}, ThroughCursor: query.ThroughCursor}, s.err
}

func historyHTTP(t *testing.T, stub *historyHTTPStub, suffix string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	New(Services{Chat: stub}).ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/chat/"+suffix, nil))
	return response
}

func TestHistoryHTTPPassesStableCursorAndEventScope(t *testing.T) {
	stub := &historyHTTPStub{}
	response := historyHTTP(t, stub, "conversation-page?workspaceId=w&conversationId=c&limit=50&beforeOrdinal=29&beforeMessageId=message")
	if response.Code != http.StatusOK || stub.page.Limit != 50 || stub.page.Before == nil || stub.page.Before.Ordinal != 29 || stub.page.Before.ID != "message" {
		t.Fatalf("message cursor changed: %+v status=%d %s", stub.page, response.Code, response.Body)
	}
	response = historyHTTP(t, stub, "event-history?workspaceId=w&conversationId=c&afterCursor=10&throughCursor=100&limit=128&turnIds=one&turnIds=two")
	if response.Code != http.StatusOK || stub.events.AfterCursor != 10 || stub.events.ThroughCursor != 100 || len(stub.events.TurnIDs) != 2 || stub.events.TurnIDs[1] != "two" {
		t.Fatalf("event range changed: %+v status=%d %s", stub.events, response.Code, response.Body)
	}
	response = historyHTTP(t, stub, "conversation-page?workspaceId=w&conversationId=c&turnId=old-turn")
	if response.Code != http.StatusOK || stub.page.TurnID != "old-turn" {
		t.Fatal("turn-only link lost its locator", response.Code, stub.page)
	}
}

func TestHistoryHTTPRejectsMalformedRangesBeforeCallingService(t *testing.T) {
	for _, suffix := range []string{
		"conversation-page?workspaceId=w&conversationId=c&limit=201",
		"conversation-page?workspaceId=w&conversationId=c&limit=-1",
		"conversation-page?workspaceId=w&conversationId=c&beforeMessageId=one",
		"conversation-page?workspaceId=w&conversationId=c&beforeOrdinal=2",
		"conversation-page?workspaceId=w&conversationId=c&beforeOrdinal=2&beforeMessageId=one&messageId=two",
		"conversation-page?workspaceId=w&conversationId=c&beforeOrdinal=2&beforeMessageId=one&turnId=two",
		"conversation-page?workspaceId=w&conversationId=c&messageId=one&turnId=two",
		"conversation-page?workspaceId=w&conversationId=c&limit=1&limit=2",
		"event-history?workspaceId=w&conversationId=c&throughCursor=5&afterCursor=6",
		"event-history?workspaceId=w&conversationId=c&throughCursor=-1",
		"event-history?workspaceId=w&conversationId=c&throughCursor=5&limit=257",
		"event-history?workspaceId=w&conversationId=c&afterCursor=1",
		"event-history?workspaceId=w&conversationId=c&throughCursor=5&unknown=1",
	} {
		t.Run(suffix, func(t *testing.T) {
			stub := &historyHTTPStub{}
			response := historyHTTP(t, stub, suffix)
			if response.Code != http.StatusBadRequest || stub.calls != 0 {
				t.Fatalf("invalid range called service: %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestHistoryHTTPPreservesAccessAndConflictFailures(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		err    error
		status int
	}{
		{"forbidden", chat.ErrForbidden, http.StatusForbidden},
		{"conflict", chat.ErrConflict, http.StatusConflict},
		{"missing", chat.ErrNotFound, http.StatusNotFound},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			stub := &historyHTTPStub{err: scenario.err}
			response := historyHTTP(t, stub, "conversation-page?workspaceId=w&conversationId=c")
			if response.Code != scenario.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body)
			}
		})
	}
	stub := &historyHTTPStub{}
	response := historyHTTP(t, stub, "conversation-page?workspaceId=foreign&conversationId=c")
	if response.Code != http.StatusForbidden || stub.calls != 0 {
		t.Fatal("foreign workspace reached service")
	}
}

type sendPagedStub struct {
	historyHTTPStub
	getCalls int
}

func (s *sendPagedStub) SubmitTurn(_ context.Context, _ iam.Principal, q chat.SubmitTurnRequest) (chat.Acceptance, error) {
	return chat.Acceptance{Conversation: chat.Conversation{ID: "c", WorkspaceID: q.WorkspaceID}}, nil
}

func (s *sendPagedStub) SubmitMainInput(_ context.Context, _ iam.Principal, q chat.SubmitTurnRequest) (chat.Acceptance, error) {
	return chat.Acceptance{Conversation: chat.Conversation{ID: "c", WorkspaceID: q.WorkspaceID}}, nil
}

func (s *sendPagedStub) GetConversation(context.Context, iam.Principal, string, string) (chat.ConversationDetail, error) {
	s.getCalls++
	return chat.ConversationDetail{}, nil
}

func TestSendChatAndMainInputReturnPagedDetailWhenSupported(t *testing.T) {
	for _, path := range []string{"/api/v1/chat/send", "/api/v1/chat/main-input-send"} {
		t.Run(path, func(t *testing.T) {
			stub := &sendPagedStub{}
			req := authenticatedRequest(http.MethodPost, path, []byte(`{"workspaceId":"w","conversationId":"c","text":"hi"}`))
			req.Header.Set("Idempotency-Key", "paged-send-key")
			res := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(res, req)
			if res.Code != http.StatusAccepted || stub.calls != 1 || stub.page.Limit != 50 || stub.getCalls != 0 {
				t.Fatalf("path=%s status=%d pageCalls=%d limit=%d fullGetCalls=%d body=%s", path, res.Code, stub.calls, stub.page.Limit, stub.getCalls, res.Body.String())
			}
		})
	}
}
