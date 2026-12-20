package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type conversationArchiveHTTPStub struct {
	directoryHTTPStub
	archivedRequest chat.ArchiveConversationRequest
	archiveErr      error
	archivedPage    chat.ConversationPage
	archivedPageErr error
	archivedCalls   int
}

func (s *conversationArchiveHTTPStub) ArchiveConversation(_ context.Context, _ iam.Principal, req chat.ArchiveConversationRequest) (chat.Conversation, error) {
	s.archivedRequest = req
	if s.archiveErr != nil {
		return chat.Conversation{}, s.archiveErr
	}
	return chat.Conversation{
		ID:                 req.ConversationID,
		WorkspaceID:        req.WorkspaceID,
		Type:               chat.ConversationTypeAgentSession,
		Archived:           req.Archived,
		LastMessagePreview: "归档摘要",
	}, nil
}

func (s *conversationArchiveHTTPStub) ListArchivedConversationsPage(_ context.Context, _ iam.Principal, _ string, page, size int) (chat.ConversationPage, error) {
	s.archivedCalls++
	s.page, s.size = page, size
	if s.archivedPageErr != nil {
		return chat.ConversationPage{}, s.archivedPageErr
	}
	return s.archivedPage, nil
}

func TestConversationArchiveEndpointAndArchivedListQuery(t *testing.T) {
	stub := &conversationArchiveHTTPStub{
		archivedPage: chat.ConversationPage{
			Items: []chat.Conversation{{
				ID:                 "qc-arch-1",
				WorkspaceID:        "w",
				Type:               chat.ConversationTypeAgentSession,
				Archived:           true,
				LastMessagePreview: "最后一句消息",
			}},
			Total: 1,
		},
	}
	handler := New(Services{Chat: stub})

	// 1. POST /api/v1/chat/conversation-archive succeeds
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-archive", []byte(`{"workspaceId":"w","conversationId":"qc-arch-1","archived":true}`)))
	if rec.Code != http.StatusOK || stub.archivedRequest.ConversationID != "qc-arch-1" || !stub.archivedRequest.Archived {
		t.Fatalf("archive endpoint status=%d body=%s req=%+v", rec.Code, rec.Body.String(), stub.archivedRequest)
	}

	// 2. Conflict maps to 409
	stub.archiveErr = chat.ErrConflict
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-archive", []byte(`{"workspaceId":"w","conversationId":"proj-main","archived":true}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on conflict, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. GET /api/v1/chat/conversation-list?archived=true reads archived quick chats
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-list?workspaceId=w&conversationType=agent_session&archived=true&page=2&size=50", nil))
	if rec.Code != http.StatusOK || stub.archivedCalls != 1 || stub.page != 2 || stub.size != 50 {
		t.Fatalf("archived list status=%d calls=%d page=%d size=%d body=%s", rec.Code, stub.archivedCalls, stub.page, stub.size, rec.Body.String())
	}
	var listResp struct {
		Data  []chat.Conversation `json:"data"`
		Total int                 `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || listResp.Total != 1 || len(listResp.Data) != 1 || !listResp.Data[0].Archived {
		t.Fatalf("unexpected archived list response: %s err=%v", rec.Body.String(), err)
	}

	// 4. GET archived=true with assistant_chat returns empty list without hitting archived quick chat reader
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-list?workspaceId=w&conversationType=assistant_chat&archived=true", nil))
	if rec.Code != http.StatusOK || stub.archivedCalls != 1 {
		t.Fatalf("assistant archived list status=%d archivedCalls=%d", rec.Code, stub.archivedCalls)
	}

	// 5. Invalid archived query returns 400
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-list?workspaceId=w&archived=maybe", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid archived param, got %d", rec.Code)
	}

	// 6. Legacy service without archive capability returns 503
	legacyHandler := New(Services{Chat: &directoryHTTPStub{}})
	rec = httptest.NewRecorder()
	legacyHandler.ServeHTTP(rec, authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-archive", []byte(`{"workspaceId":"w","conversationId":"qc-1","archived":true}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when capability absent, got %d", rec.Code)
	}
}
