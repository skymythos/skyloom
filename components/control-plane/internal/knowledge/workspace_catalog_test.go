package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestListAccessibleInWorkspaceKeepsAuthorizationSource(t *testing.T) {
	service, repository, principal := workspaceCatalogFixture(t)
	assertWorkspaceCatalog(t, service, principal, "workspace-a", []string{"current", "current-self", "public", "shared"})
	assertWorkspaceCatalog(t, service, principal, "workspace-b", []string{"member-only", "personal-elsewhere", "public", "shared", "wrong-target"})
	all, err := service.ListAccessible(t.Context(), principal)
	if err != nil {
		t.Fatal(err)
	}
	assertCatalogIDs(t, all, []string{"current", "current-self", "member-only", "personal-elsewhere", "public", "shared", "wrong-target"})
	if err := repository.RevokeGrant(t.Context(), "grant-shared", "owner", time.Now()); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceCatalog(t, service, principal, "workspace-a", []string{"current", "current-self", "public"})
}

func TestListAccessibleInWorkspacePreservesReadablePublicOrganizations(t *testing.T) {
	service, _, principal := workspaceCatalogFixture(t)
	principal.OrganizationIDs = append(principal.OrganizationIDs, "org-other")
	assertWorkspaceCatalog(t, service, principal, "workspace-a", []string{"current", "current-self", "foreign-public", "public", "shared"})
}

func TestListAccessibleInWorkspacePreservesSystemAdminAccess(t *testing.T) {
	service, _, principal := workspaceCatalogFixture(t)
	principal.SystemAdmin = true
	principal.WorkspaceIDs = nil
	principal.OrganizationIDs = nil
	assertWorkspaceCatalog(t, service, principal, "workspace-a", []string{"current", "current-self", "foreign-public", "other-self", "public", "shared"})
}

func TestListAccessibleInWorkspaceRejectsInvalidWorkspaceAndAnonymous(t *testing.T) {
	service, _, principal := workspaceCatalogFixture(t)
	for _, workspaceID := range []string{"", " ", "workspace-other"} {
		if _, err := service.ListAccessibleInWorkspace(t.Context(), principal, workspaceID); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("workspace %q: error=%v, want forbidden", workspaceID, err)
		}
	}
	principal.SubjectID = ""
	if _, err := service.ListAccessibleInWorkspace(t.Context(), principal, "workspace-a"); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("anonymous error=%v, want forbidden", err)
	}
}

func TestListAccessibleInWorkspacePropagatesGrantFailure(t *testing.T) {
	service, repository, principal := workspaceCatalogFixture(t)
	knowledge.SetRepository(service, workspaceCatalogGrantFailure{Repository: repository})
	if _, err := service.ListAccessibleInWorkspace(t.Context(), principal, "workspace-a"); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("grant read failure=%v, want backend unavailable", err)
	}
}

func workspaceCatalogFixture(t *testing.T) (*knowledge.Service, *knowledgetest.MemoryRepository, knowledge.Principal) {
	t.Helper()
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: &testBackend{}, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a", "workspace-b"}}
	rows := []struct {
		id, workspace, subject string
		scope                  knowledge.KnowledgeScope
	}{
		{"current", "workspace-a", "owner", knowledge.KnowledgeScopeWorkspace},
		{"current-self", "workspace-a", "viewer", knowledge.KnowledgeScopeSelf},
		{"other-self", "workspace-a", "owner", knowledge.KnowledgeScopeSelf},
		{"member-only", "workspace-b", "owner", knowledge.KnowledgeScopeWorkspace},
		{"personal-elsewhere", "workspace-b", "viewer", knowledge.KnowledgeScopeSelf},
		{"shared", "workspace-b", "owner", knowledge.KnowledgeScopeWorkspace},
		{"wrong-target", "workspace-source", "owner", knowledge.KnowledgeScopeWorkspace},
		{"revoked", "workspace-source", "owner", knowledge.KnowledgeScopeWorkspace},
		{"public", "workspace-source", "owner", knowledge.KnowledgeScopePublic},
		{"foreign-public", "workspace-source", "owner", knowledge.KnowledgeScopePublic},
		{"unpublished", "workspace-a", "owner", knowledge.KnowledgeScopeWorkspace},
		{"archived", "workspace-a", "owner", knowledge.KnowledgeScopeWorkspace},
	}
	for _, row := range rows {
		base := knowledge.KnowledgeBase{ID: row.id, OrganizationID: "org-a", OwnerWorkspaceID: row.workspace, OwnerSubjectID: row.subject, Scope: row.scope, Status: knowledge.KnowledgeBaseActive}
		if row.id == "foreign-public" {
			base.OrganizationID = "org-other"
		}
		if row.id == "archived" {
			base.Status = knowledge.KnowledgeBaseArchived
		}
		if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
			t.Fatal(err)
		}
		if row.id == "unpublished" {
			continue
		}
		if err := repository.CreateDocument(t.Context(), knowledge.Document{ID: "doc-" + row.id, KnowledgeBaseID: row.id, PublishedRevisionID: "published-" + row.id}); err != nil {
			t.Fatal(err)
		}
	}
	seedWorkspaceCatalogGrants(t, repository)
	return service, repository, principal
}

func seedWorkspaceCatalogGrants(t *testing.T, repository *knowledgetest.MemoryRepository) {
	t.Helper()
	revokedAt := time.Now()
	for _, grant := range []knowledge.Grant{
		{ID: "grant-shared", KnowledgeBaseID: "shared", GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-a"},
		{ID: "grant-non-workspace", KnowledgeBaseID: "member-only", GranteeType: "subject", WorkspaceID: "workspace-a"},
		{ID: "grant-wrong", KnowledgeBaseID: "wrong-target", GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"},
		{ID: "grant-revoked", KnowledgeBaseID: "revoked", GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-a", RevokedAt: &revokedAt},
	} {
		if err := repository.SaveGrant(t.Context(), grant); err != nil {
			t.Fatal(err)
		}
	}
}

func assertWorkspaceCatalog(t *testing.T, service *knowledge.Service, principal knowledge.Principal, workspaceID string, want []string) {
	t.Helper()
	bases, err := service.ListAccessibleInWorkspace(t.Context(), principal, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	assertCatalogIDs(t, bases, want)
}

func assertCatalogIDs(t *testing.T, bases []knowledge.KnowledgeBase, want []string) {
	t.Helper()
	ids := make([]string, 0, len(bases))
	for _, base := range bases {
		ids = append(ids, base.ID)
	}
	slices.Sort(ids)
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("catalog IDs=%v, want %v", ids, want)
	}
}

type workspaceCatalogGrantFailure struct{ knowledge.Repository }

func (repository workspaceCatalogGrantFailure) ListGrants(ctx context.Context, knowledgeBaseID string) ([]knowledge.Grant, error) {
	if knowledgeBaseID == "member-only" {
		return nil, knowledge.ErrBackendUnavailable
	}
	return repository.Repository.ListGrants(ctx, knowledgeBaseID)
}
