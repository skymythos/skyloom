package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type directoryLegacyRepository struct {
	workspaceagent.Repository
	items []workspaceagent.Conversation
	calls int
	err   error
}

func (r *directoryLegacyRepository) ListConversations(_ context.Context, owner, workspace string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	r.calls++
	if owner != "owner" || workspace != "workspace" || kind != workspaceagent.ConversationTypeAgentSession {
		return nil, workspaceagent.ErrForbidden
	}
	return r.items, r.err
}

func (r *directoryLegacyRepository) FilterPersonalConversations(_ context.Context, owner, workspace string, items []workspaceagent.Conversation) ([]workspaceagent.Conversation, error) {
	if owner != "owner" || workspace != "workspace" {
		return nil, workspaceagent.ErrForbidden
	}
	return workspaceagent.ExcludeConversationIDs(items, []string{"group"}), nil
}

type directoryPagedRepository struct {
	directoryLegacyRepository
	query            api.ConversationListQuery
	owner, workspace string
	pageCalls        int
}

func (r *directoryPagedRepository) ListPersonalConversationPage(_ context.Context, owner, workspace string, kind workspaceagent.ConversationType, query api.ConversationListQuery) (workspaceagent.ConversationPage, error) {
	r.pageCalls++
	r.owner, r.workspace, r.query = owner, workspace, query
	return workspaceagent.ConversationPage{Items: []workspaceagent.Conversation{{ID: "already-paged"}}, Total: 123}, r.err
}

func TestConversationDirectoryApplicationKeepsPrincipalScope(t *testing.T) {
	r := &directoryPagedRepository{}
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	for _, principal := range []identity.Principal{
		{WorkspaceIDs: []string{"workspace"}},
		{SubjectID: "owner", WorkspaceIDs: []string{"other"}},
	} {
		if _, err = a.ListPersonalConversationsPage(t.Context(), principal, "workspace", workspaceagent.ConversationTypeAgentSession, 1, 10); !errors.Is(err, workspaceagent.ErrForbidden) || r.pageCalls != 0 {
			t.Fatalf("unauthorized directory read reached repository: calls=%d err=%v", r.pageCalls, err)
		}
	}
	page, err := a.ListPersonalConversationsPage(t.Context(), identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}, " workspace ", workspaceagent.ConversationTypeAgentSession, 3, 10)
	if err != nil || r.owner != "owner" || r.workspace != "workspace" || r.query.Offset != 20 || r.query.Limit != 10 || r.pageCalls != 1 || page.Total != 123 || len(page.Items) != 1 || r.calls != 0 {
		t.Fatalf("authority/page changed: owner=%s workspace=%s query=%+v page=%+v err=%v", r.owner, r.workspace, r.query, page, err)
	}
}

func TestConversationDirectoryServiceValidatesBeforeRepository(t *testing.T) {
	r := &directoryPagedRepository{}
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	maxInt := int(^uint(0) >> 1)
	for _, q := range []struct {
		owner, workspace string
		kind             workspaceagent.ConversationType
		page, size       int
	}{
		{"", "workspace", "", 1, 10}, {"owner", " ", "", 1, 10},
		{"owner", "workspace", "unknown", 1, 10}, {"owner", "workspace", "", 0, 10},
		{"owner", "workspace", "", 1, 0}, {"owner", "workspace", "", 1, 101},
		{"owner", "workspace", "", maxInt, 100},
	} {
		if _, err = s.ListPersonalConversationsPage(t.Context(), q.owner, q.workspace, q.kind, q.page, q.size); !errors.Is(err, workspaceagent.ErrInvalid) || r.pageCalls != 0 {
			t.Fatalf("invalid query reached repository: %+v calls=%d err=%v", q, r.pageCalls, err)
		}
	}
}

func TestConversationDirectoryLegacyFiltersBeforePaginationAndPreservesErrors(t *testing.T) {
	r := &directoryLegacyRepository{items: []workspaceagent.Conversation{{ID: "group"}, {ID: "one"}, {ID: "two"}, {ID: "three"}}}
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ListPersonalConversationsPage(t.Context(), " owner ", " workspace ", workspaceagent.ConversationTypeAgentSession, 2, 2)
	if err != nil || page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID != "three" {
		t.Fatalf("legacy filtered after slice: %+v %v", page, err)
	}
	page, err = s.ListPersonalConversationsPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, 3, 2)
	if err != nil || page.Total != 3 || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("empty page lost total: %+v %v", page, err)
	}
	r.err = errors.New("directory unavailable")
	if _, err = s.ListPersonalConversationsPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, 1, 2); !errors.Is(err, r.err) {
		t.Fatalf("read error became empty directory: %v", err)
	}
}
