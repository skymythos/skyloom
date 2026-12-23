package knowledge_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresControlMetadataAndCredentialCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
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
	suffix := strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	organizationID, workspaceID, baseID, releaseID, grantID, evidenceID := "org-"+suffix, "workspace-"+suffix, "base-"+suffix, "release-"+suffix, "grant-"+suffix, "evidence-"+suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.external_documents WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.recall_evidence WHERE id=$1`, evidenceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.tombstones WHERE knowledge_base_id=$1`, baseID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.grants WHERE knowledge_base_id=$1`, baseID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.releases WHERE knowledge_base_id=$1`, baseID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.knowledge_bases WHERE id=$1`, baseID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.organization_runtime_credentials WHERE organization_id=$1`, organizationID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.organization_runtimes WHERE organization_id=$1`, organizationID)
	})
	now := time.Now().UTC()
	credential := knowledge.RuntimeCredential{APIKey: knowledge.SecretEnvelope{Ciphertext: "runtime", KeyVersion: "v1"}}
	binding, err := repository.SaveOrganizationRuntime(t.Context(), knowledge.OrganizationRuntimeBinding{OrganizationID: organizationID, BaseURL: "https://lightrag.invalid", UpdatedBy: "test", UpdatedAt: now}, credential, 0)
	if err != nil || binding.Revision != 1 {
		t.Fatalf("binding=%#v err=%v", binding, err)
	}
	if _, err = repository.SaveOrganizationRuntime(t.Context(), binding, credential, 0); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("expected backend CAS conflict, got %v", err)
	}
	base := knowledge.KnowledgeBase{ID: baseID, OrganizationID: organizationID, OwnerWorkspaceID: workspaceID, Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks", DraftBackendKBID: "draft", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	folders := []knowledge.Folder{
		{ID: "folder-parent-" + suffix, KnowledgeBaseID: baseID, Path: "test", Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now},
		{ID: "folder-child-" + suffix, KnowledgeBaseID: baseID, Path: "test/dir1", Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now},
	}
	if err = repository.CreateFolderHierarchy(t.Context(), folders); err != nil {
		t.Fatalf("create folder hierarchy: %v", err)
	}
	if err = repository.CreateFolderHierarchy(t.Context(), []knowledge.Folder{
		{ID: "folder-partial-" + suffix, KnowledgeBaseID: baseID, Path: "partial", Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now},
		{ID: "folder-duplicate-" + suffix, KnowledgeBaseID: baseID, Path: "test/dir1", Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now},
	}); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("expected atomic folder conflict, got %v", err)
	}
	storedFolders, err := repository.ListFolders(t.Context(), baseID)
	if err != nil || len(storedFolders) != 2 {
		t.Fatalf("folder hierarchy after rollback=%#v err=%v", storedFolders, err)
	}
	release := knowledge.Release{ID: releaseID, KnowledgeBaseID: baseID, BackendKBID: "published", SourceRevision: 1, Status: knowledge.ReleaseReady, PublishedBy: "test", CreatedAt: now, ReadyAt: &now}
	if err = repository.CreateRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	grant := knowledge.Grant{ID: grantID, KnowledgeBaseID: baseID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "viewer", GrantedBy: "test", GrantedAt: now}
	if err = repository.SaveGrant(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	if err = repository.SaveGrant(t.Context(), knowledge.Grant{ID: grantID + "-duplicate", KnowledgeBaseID: baseID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "viewer", GrantedBy: "test", GrantedAt: now}); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("expected active grant conflict, got %v", err)
	}
	if err = repository.RevokeGrant(t.Context(), grantID, "test", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = repository.SaveGrant(t.Context(), knowledge.Grant{ID: grantID + "-replacement", KnowledgeBaseID: baseID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "viewer", GrantedBy: "test", GrantedAt: now.Add(2 * time.Second)}); err != nil {
		t.Fatalf("replacement after revoke: %v", err)
	}
	if err = repository.SaveRecallEvidence(t.Context(), knowledge.RecallEvidence{ID: evidenceID, TaskID: "task", SubjectID: "viewer", OrganizationID: organizationID, WorkspaceID: workspaceID, Query: "restart", AuthorizedKBs: []string{baseID}, IndexVersions: []string{releaseID}, HitCount: 1, QueriedAt: now}); err != nil {
		t.Fatal(err)
	}
	external := knowledge.ExternalDocumentBinding{WorkspaceID: workspaceID, ProjectID: "project", Provider: "lark", ExternalDocumentID: "doc", KnowledgeBaseID: baseID, BackendDocumentID: "backend-doc", ContentSHA256: strings.Repeat("b", 64), UpdatedAt: now}
	if err = repository.SaveExternalDocument(t.Context(), external, 0); err != nil {
		t.Fatal(err)
	}
	storedExternal, err := repository.GetExternalDocument(t.Context(), workspaceID, "project", "lark", "doc")
	if err != nil || storedExternal.Revision != 1 || storedExternal.BackendDocumentID != "backend-doc" {
		t.Fatalf("external document=%#v err=%v", storedExternal, err)
	}
	platformModelID := uuid.NewString()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.platform_models WHERE id=$1`, platformModelID)
	})
	platformModel, saveErr := repository.SavePlatformModel(t.Context(), knowledge.PlatformModel{ID: platformModelID, GatewayID: "gateway-integration-test", GatewayModel: "coding", DisplayName: "Embedding", Type: knowledge.DataPlaneModelEmbedding, Default: true, Parameters: knowledge.DataPlaneModelParameters{EmbeddingDimension: 3072}, UpdatedBy: "user-integration-test", UpdatedAt: now}, 0)
	if saveErr != nil || platformModel.Revision != 1 {
		t.Fatalf("platform model=%#v err=%v", platformModel, saveErr)
	}
}

func TestPostgresResumeDocumentRevisionCASKeepsPublished(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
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
	suffix := uuid.NewString()
	now := time.Now().UTC()
	baseID, docID := "base-"+suffix, "doc-"+suffix
	base := knowledge.KnowledgeBase{ID: baseID, OrganizationID: "org-" + suffix, OwnerWorkspaceID: "workspace-" + suffix, Scope: knowledge.KnowledgeScopeWorkspace, Name: "resume", DraftBackendKBID: "draft", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM knowledge_control.knowledge_bases WHERE id=$1`, baseID)
	})
	document := knowledge.Document{ID: docID, KnowledgeBaseID: baseID, Path: "a.md", Title: "a", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", DraftSource: knowledge.BackendSource{ObjectKey: "org/x/knowledge/" + docID + "/source/a.md", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}, DraftRevision: 1, PublishedRevisionID: "published", CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now}
	if err = repository.CreateDocument(t.Context(), document); err != nil {
		t.Fatal(err)
	}
	published := knowledge.DocumentRevision{ID: "published", DocumentID: docID, RevisionNumber: 1, Path: "a.md", Title: "a", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", Source: document.DraftSource, Status: "ready", PublishedBy: "test", CreatedAt: now}
	failed := published
	failed.ID = "failed"
	failed.RevisionNumber = 2
	failed.Status = "failed"
	if _, err = pool.Exec(t.Context(), `INSERT INTO knowledge_control.document_revisions(`+knowledge.DocumentRevisionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'build',$10,'',$11,$12,NULL),($13,$2,$14,$4,$5,$6,$7,$8,$9,'old',$15,'',$11,$12,NULL)`, published.ID, docID, published.RevisionNumber, published.Path, published.Title, published.Kind, published.ContentType, published.Source.ObjectKey, published.Source.SHA256, published.Status, published.PublishedBy, published.CreatedAt, failed.ID, failed.RevisionNumber, failed.Status); err != nil {
		t.Fatal(err)
	}
	if err = repository.ResumeDocumentRevision(t.Context(), failed, published.ID); err != nil {
		t.Fatal(err)
	}
	if err = repository.ResumeDocumentRevision(t.Context(), failed, published.ID); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("second resume=%v", err)
	}
	stored, err := repository.GetDocument(t.Context(), docID)
	if err != nil || stored.PublishedRevisionID != published.ID || stored.PendingPublishedRevisionID != failed.ID {
		t.Fatalf("stored=%#v err=%v", stored, err)
	}
}

// 同一事务内的版本冲突不能留下正文指针或额外历史记录。
func TestPostgresSaveDocumentVersionAtomicCAS(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	base := knowledge.KnowledgeBase{ID: uuid.NewString(), OrganizationID: "org", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test", DraftBackendKBID: "backend", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedAt: now}
	if err = repo.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	doc := knowledge.Document{ID: uuid.NewString(), KnowledgeBaseID: base.ID, Path: "one.md", Title: "one", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftSource: knowledge.BackendSource{ObjectKey: "key", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now}
	first := knowledge.DocumentRevision{ID: uuid.NewString(), DocumentID: doc.ID, Path: doc.Path, Title: doc.Title, Kind: doc.Kind, ContentType: doc.ContentType, Source: doc.DraftSource, Status: "queued", PublishedBy: "test", CreatedAt: now}
	if err = repo.SaveDocumentVersion(t.Context(), doc, &first, 0, true); err != nil {
		t.Fatal(err)
	}
	next := first
	next.ID = uuid.NewString()
	next.Title = "changed"
	doc.Title = next.Title
	if err = repo.SaveDocumentVersion(t.Context(), doc, &next, 1, false); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("pending CAS err=%v", err)
	}
	stored, err := repo.GetDocument(t.Context(), doc.ID)
	if err != nil || stored.Title != "one" || stored.DraftRevision != 1 || stored.PendingPublishedRevisionID != first.ID {
		t.Fatalf("document=%+v err=%v", stored, err)
	}
	versions, err := repo.ListDocumentRevisions(t.Context(), doc.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions=%+v err=%v", versions, err)
	}
	// 升级前已保存但尚无历史版本的正文，读取后可按原 revision 保存成第一条版本。
	legacy := doc
	legacy.ID, legacy.Path, legacy.DraftRevision = uuid.NewString(), "legacy.md", 6
	if err = repo.CreateDocument(t.Context(), legacy); err != nil {
		t.Fatal(err)
	}
	before, err := repo.GetDocument(t.Context(), legacy.ID)
	if err != nil || before.DraftRevision != 6 || before.DraftSource.ObjectKey != "key" {
		t.Fatalf("legacy before=%+v err=%v", before, err)
	}
	upgraded := first
	upgraded.ID, upgraded.DocumentID, upgraded.RevisionNumber = uuid.NewString(), legacy.ID, 0
	if err = repo.SaveDocumentVersion(t.Context(), legacy, &upgraded, 6, false); err != nil {
		t.Fatal(err)
	}
	after, err := repo.GetDocument(t.Context(), legacy.ID)
	if err != nil || after.DraftRevision != 7 || after.PendingPublishedRevisionID != upgraded.ID || upgraded.RevisionNumber != 1 {
		t.Fatalf("legacy after=%+v revision=%+v err=%v", after, upgraded, err)
	}

}

// 更新观察在 revision 行锁上等待时，提升事务先清掉 pending，旧观察不能覆盖 ready。
func TestPostgresStaleObservationWaitsForPromotion(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	base := knowledge.KnowledgeBase{ID: uuid.NewString(), OrganizationID: "org", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test", DraftBackendKBID: "backend", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedAt: now}
	if err = repo.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	doc := knowledge.Document{ID: uuid.NewString(), KnowledgeBaseID: base.ID, Path: "one.md", Title: "one", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftSource: knowledge.BackendSource{ObjectKey: "key", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}, CreatedBy: "test", CreatedAt: now, UpdatedBy: "test", UpdatedAt: now}
	revision := knowledge.DocumentRevision{ID: uuid.NewString(), DocumentID: doc.ID, Path: doc.Path, Title: doc.Title, Kind: doc.Kind, ContentType: doc.ContentType, Source: doc.DraftSource, Status: "queued", PublishedBy: "test", CreatedAt: now}
	if err = repo.SaveDocumentVersion(t.Context(), doc, &revision, 0, true); err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var pid int
	if err = tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `UPDATE knowledge_control.document_revisions SET status='ready' WHERE id=$1`, revision.ID); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- repo.UpdateDocumentRevision(t.Context(), revision) }()
	deadline, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		var blocked bool
		if err = pool.QueryRow(deadline, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("旧观察没有进入行锁等待")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err = tx.Exec(t.Context(), `UPDATE knowledge_control.documents SET published_revision_id=$2,pending_published_revision_id='' WHERE id=$1`, doc.ID, revision.ID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = <-result; !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale observation err=%v", err)
	}
	stored, err := repo.GetDocumentRevision(t.Context(), revision.ID)
	if err != nil || stored.Status != "ready" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}
