package knowledgehttp

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type progressKnowledge struct {
	fakeKnowledge
	detail knowledge.Detail
	err    error
}

func (s progressKnowledge) GetDetail(context.Context, knowledge.Principal, string) (knowledge.Detail, error) {
	return s.detail, s.err
}

func (s progressKnowledge) GetMetadata(context.Context, knowledge.Principal, string) (knowledge.Detail, error) {
	return s.detail, s.err
}

func TestKnowledgeDetailKeepsProgressIndependentFromWritePermission(t *testing.T) {
	t.Parallel()
	checkedAt := time.Date(2026, 11, 8, 1, 0, 0, 0, time.UTC)
	detail := knowledge.Detail{
		KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-1"},
		CanManage:     false,
		Documents:     []knowledge.BackendDocument{{ID: "private-draft-id", Title: "private-draft-title"}},
		IndexProgress: &knowledge.IndexProgress{Total: 231, Ready: 1, Pending: 229, Processing: 1, CheckedAt: &checkedAt},
	}
	handler := New(Config{Knowledge: progressKnowledge{detail: detail}})
	principal := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceMember}}}
	response := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-1", "", principal)
	body := assertKnowledgeEnvelope(t, response, http.StatusOK, "ok")
	data := body.Data.(map[string]any)
	progress := data["indexProgress"].(map[string]any)
	if data["canManage"] != false || data["canDelete"] != false || progress["total"] != float64(231) || progress["ready"] != float64(1) || progress["pending"] != float64(229) || progress["processing"] != float64(1) {
		t.Fatalf("progress changed permission or lost queue: %s", response.Body.String())
	}
	if progress["checkedAt"] != "2026-11-08T01:00:00Z" || len(progress) != 8 {
		t.Fatalf("incomplete progress contract: %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), "private-draft") || strings.Contains(response.Body.String(), "\"documents\"") {
		t.Fatalf("progress exposed draft metadata: %s", response.Body.String())
	}
}

func TestKnowledgeDetailSerializesCanDelete(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}
	for _, want := range []bool{true, false} {
		handler := New(Config{Knowledge: progressKnowledge{detail: knowledge.Detail{
			KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-1"},
			CanManage:     true,
			CanDelete:     want,
		}}})
		response := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-1&includeIndexProgress=false", "", principal)
		body := assertKnowledgeEnvelope(t, response, http.StatusOK, "ok")
		data := body.Data.(map[string]any)
		if data["canDelete"] != want {
			t.Fatalf("canDelete = %v, want %v; body=%s", data["canDelete"], want, response.Body.String())
		}
	}
}

func TestKnowledgeDetailOmitsUnavailableProgress(t *testing.T) {
	t.Parallel()
	handler := New(Config{Knowledge: progressKnowledge{detail: knowledge.Detail{KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-1"}}}})
	principal := iam.Principal{SubjectID: "external-reader", WorkspaceIDs: []string{"workspace-2"}}
	response := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-1", "", principal)
	body := assertKnowledgeEnvelope(t, response, http.StatusOK, "ok")
	if _, exists := body.Data.(map[string]any)["indexProgress"]; exists {
		t.Fatalf("unavailable progress must be absent: %s", response.Body.String())
	}
}

func TestKnowledgeDetailDoesNotExposeProgressAfterAccessDenied(t *testing.T) {
	t.Parallel()
	handler := New(Config{Knowledge: progressKnowledge{err: knowledge.ErrForbidden}})
	principal := iam.Principal{SubjectID: "outsider"}
	response := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-1", "", principal)
	assertKnowledgeEnvelope(t, response, http.StatusForbidden, "knowledge.forbidden")
	if strings.Contains(response.Body.String(), "indexProgress") {
		t.Fatalf("denial leaked progress: %s", response.Body.String())
	}
}

type metadataKnowledge struct {
	fakeKnowledge
	detailCalls   int
	metadataCalls int
}

func (s *metadataKnowledge) GetDetail(context.Context, knowledge.Principal, string) (knowledge.Detail, error) {
	s.detailCalls++
	return knowledge.Detail{KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-1"}, IndexProgress: &knowledge.IndexProgress{Total: 1}}, nil
}

func (s *metadataKnowledge) GetMetadata(context.Context, knowledge.Principal, string) (knowledge.Detail, error) {
	s.metadataCalls++
	return knowledge.Detail{KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-1"}}, nil
}

func TestKnowledgeGetStrictlySelectsMetadataMode(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceMember}}}
	cases := []struct {
		query              string
		status             int
		detail, metadata   int
		includeIndexStatus bool
	}{
		{"", http.StatusOK, 1, 0, true},
		{"&includeIndexProgress=true", http.StatusOK, 1, 0, true},
		{"&includeIndexProgress=false", http.StatusOK, 0, 1, false},
		{"&includeIndexProgress=1", http.StatusBadRequest, 0, 0, false},
		{"&includeIndexProgress=TRUE", http.StatusBadRequest, 0, 0, false},
		{"&includeIndexProgress=yes", http.StatusBadRequest, 0, 0, false},
		{"&includeIndexProgress=", http.StatusBadRequest, 0, 0, false},
	}
	for _, testCase := range cases {
		fake := &metadataKnowledge{}
		handler := New(Config{Knowledge: fake})
		response := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-1"+testCase.query, "", principal)
		if testCase.status == http.StatusOK {
			body := assertKnowledgeEnvelope(t, response, testCase.status, "ok")
			_, hasProgress := body.Data.(map[string]any)["indexProgress"]
			if hasProgress != testCase.includeIndexStatus {
				t.Fatalf("query %q progress=%v body=%s", testCase.query, hasProgress, response.Body.String())
			}
		} else {
			assertKnowledgeEnvelope(t, response, testCase.status, "request.invalid")
		}
		if fake.detailCalls != testCase.detail || fake.metadataCalls != testCase.metadata {
			t.Fatalf("query %q detail=%d metadata=%d, want %d/%d", testCase.query, fake.detailCalls, fake.metadataCalls, testCase.detail, testCase.metadata)
		}
	}
}
