package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

type directoryLegacyHTTPStub struct {
	chatFilesStub
	legacyCalls int
	err         error
}

func (s *directoryLegacyHTTPStub) ListPersonalConversations(_ context.Context, p iam.Principal, workspace string, kind chat.ConversationType) ([]chat.Conversation, error) {
	s.legacyCalls++
	if p.SubjectID != "user-1" || workspace != "w" || kind != chat.ConversationTypeAgentSession {
		return nil, chat.ErrForbidden
	}
	return []chat.Conversation{{ID: "one"}, {ID: "two"}, {ID: "three"}}, s.err
}

type directoryHTTPStub struct {
	directoryLegacyHTTPStub
	pageCalls  int
	page, size int
}

func (s *directoryHTTPStub) ListPersonalConversationsPage(_ context.Context, p iam.Principal, workspace string, kind chat.ConversationType, page, size int) (chat.ConversationPage, error) {
	s.pageCalls++
	s.page, s.size = page, size
	if p.SubjectID != "user-1" || workspace != "w" || kind != chat.ConversationTypeAgentSession {
		return chat.ConversationPage{}, chat.ErrForbidden
	}
	return chat.ConversationPage{Items: []chat.Conversation{{ID: "already-paged"}}, Total: 123}, s.err
}

func directoryHTTPResponse(t *testing.T, service ChatService, suffix string) (int, []chat.Conversation, int) {
	t.Helper()
	response := httptest.NewRecorder()
	New(Services{Chat: service}).ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-list?workspaceId=w&conversationType=agent_session"+suffix, nil))
	var envelope struct {
		Data  []chat.Conversation `json:"data"`
		Total int                 `json:"total"`
	}
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
	}
	return response.Code, envelope.Data, envelope.Total
}

func TestConversationDirectoryHTTPUsesPageCapabilityWithoutSlicingAgain(t *testing.T) {
	stub := &directoryHTTPStub{}
	status, items, total := directoryHTTPResponse(t, stub, "&page=3&size=10")
	if status != http.StatusOK || stub.pageCalls != 1 || stub.legacyCalls != 0 || stub.page != 3 || stub.size != 10 || total != 123 || len(items) != 1 || items[0].ID != "already-paged" {
		t.Fatalf("capability page sliced twice: status=%d stub=%+v items=%+v total=%d", status, stub, items, total)
	}
}

func TestConversationDirectoryHTTPLegacyCompatibilityAndErrors(t *testing.T) {
	stub := &directoryLegacyHTTPStub{}
	status, items, total := directoryHTTPResponse(t, stub, "&page=2&size=2")
	if status != http.StatusOK || stub.legacyCalls != 1 || total != 3 || len(items) != 1 || items[0].ID != "three" {
		t.Fatalf("legacy pagination changed: status=%d items=%+v total=%d", status, items, total)
	}
	status, items, total = directoryHTTPResponse(t, stub, "&page=3&size=2")
	if status != http.StatusOK || total != 3 || items == nil || len(items) != 0 {
		t.Fatalf("empty legacy page lost total: status=%d items=%+v total=%d", status, items, total)
	}
	for _, scenario := range []struct {
		err    error
		status int
	}{{chat.ErrForbidden, http.StatusForbidden}, {chat.ErrNotFound, http.StatusNotFound}, {chat.ErrInvalid, http.StatusBadRequest}} {
		stub.err = scenario.err
		status, _, _ = directoryHTTPResponse(t, stub, "&page=1&size=2")
		if status != scenario.status {
			t.Fatalf("legacy error changed: err=%v status=%d", scenario.err, status)
		}
		paged := &directoryHTTPStub{directoryLegacyHTTPStub: directoryLegacyHTTPStub{err: scenario.err}}
		status, _, _ = directoryHTTPResponse(t, paged, "&page=1&size=2")
		if status != scenario.status || paged.legacyCalls != 0 {
			t.Fatalf("capability error fell back to full reader: status=%d calls=%d", status, paged.legacyCalls)
		}
	}
}

func TestConversationDirectoryHTTPRejectsBoundsBeforeService(t *testing.T) {
	for _, suffix := range []string{"&page=0", "&size=0", "&size=101", "&page=1&page=2", "&page=" + strconv.Itoa(int(^uint(0)>>1)) + "&size=100"} {
		stub := &directoryHTTPStub{}
		status, _, _ := directoryHTTPResponse(t, stub, suffix)
		if status != http.StatusBadRequest || stub.pageCalls != 0 || stub.legacyCalls != 0 {
			t.Fatalf("invalid bounds reached service: %s status=%d pageCalls=%d legacyCalls=%d", suffix, status, stub.pageCalls, stub.legacyCalls)
		}
	}
	stub := &directoryLegacyHTTPStub{}
	_, err := readPersonalConversationPage(t.Context(), stub, iam.Principal{}, "w", "", decode.Page{Page: int(^uint(0) >> 1), Size: 100})
	if !errors.Is(err, chat.ErrInvalid) || stub.legacyCalls != 0 {
		t.Fatalf("legacy overflow reached reader: %v calls=%d", err, stub.legacyCalls)
	}
}
