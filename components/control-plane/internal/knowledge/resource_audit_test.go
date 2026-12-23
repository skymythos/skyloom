package knowledge_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestKnowledgeRepositoryPreservesCreationAuditAndRejectsStaleEditors(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testKnowledgeCreationAudit(t, knowledgetest.NewMemoryRepository()) })
	t.Run("postgres", func(t *testing.T) {
		pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		repository, err := knowledge.NewPostgresRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		testKnowledgeCreationAudit(t, repository)
	})
}

func testKnowledgeCreationAudit(t *testing.T, repository knowledge.Repository) {
	t.Helper()
	for _, author := range []string{"author", ""} {
		now := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
		base := knowledge.KnowledgeBase{ID: "audit-" + author, OrganizationID: "org", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Audit", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: author, CreatedAt: now, UpdatedBy: author, UpdatedAt: now}
		if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
			t.Fatal(err)
		}
		edit := base
		edit.CreatedBy, edit.CreatedAt = "editor", now.Add(time.Hour)
		edit.UpdatedBy, edit.UpdatedAt = "editor", now.Add(time.Minute)
		if err := repository.UpdateKnowledgeBase(t.Context(), edit, 1); err != nil {
			t.Fatal(err)
		}
		edit.UpdatedBy = "stale-editor"
		if err := repository.UpdateKnowledgeBase(t.Context(), edit, 1); !errors.Is(err, knowledge.ErrRevisionConflict) {
			t.Fatalf("stale update = %v", err)
		}
		stored, err := repository.GetKnowledgeBase(t.Context(), base.ID)
		if err != nil || stored.CreatedBy != author || !stored.CreatedAt.Equal(now) || stored.UpdatedBy != "editor" || !stored.UpdatedAt.Equal(now.Add(time.Minute)) || stored.Revision != 2 {
			t.Fatalf("persisted audit = %#v, %v", stored, err)
		}
		member := knowledge.Principal{SubjectID: "editor", WorkspaceIDs: []string{"workspace"}}
		if !member.CanManageKnowledgeBase(stored) || member.CanDeleteKnowledgeBase(stored) {
			t.Fatalf("editor gained deletion authority: %#v", stored)
		}
	}
}

func TestKnowledgeSharedEditorCannotArchiveDocumentsOrFolders(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	base := knowledge.KnowledgeBase{ID: "base", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, CreatedBy: "author", Revision: 1}
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: newDocumentWorkspaceTestBackend(), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	member := knowledge.Principal{SubjectID: "editor", WorkspaceIDs: []string{"workspace"}}
	if err = service.ArchiveWorkspaceDocument(t.Context(), member, knowledge.ArchiveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: "document"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("other member document delete = %v", err)
	}
	if err = service.ArchiveFolder(t.Context(), member, knowledge.ArchiveFolderInput{KnowledgeBaseID: base.ID, FolderID: "folder"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("other member folder delete = %v", err)
	}
}
