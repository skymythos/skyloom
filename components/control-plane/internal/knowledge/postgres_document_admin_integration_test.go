package knowledge_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func sourceBytesPostgresFixture(t *testing.T) (*knowledge.PostgresRepository, knowledge.Document) {
	t.Helper()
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
	now := time.Now().UTC().Truncate(time.Microsecond)
	base := knowledge.KnowledgeBase{ID: uuid.NewString(), OrganizationID: "org", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "容量统计", DraftBackendKBID: "backend", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "owner", CreatedAt: now, UpdatedAt: now}
	if err = repo.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	doc := knowledge.Document{ID: uuid.NewString(), KnowledgeBaseID: base.ID, Path: "source.md", Title: "原文", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftSource: knowledge.BackendSource{ObjectKey: "org/org/knowledge/source", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}, DraftRevision: 1, CreatedBy: "owner", CreatedAt: now, UpdatedBy: "owner", UpdatedAt: now}
	return repo, doc
}

func requireSourceBytes(t *testing.T, repo *knowledge.PostgresRepository, id string, want *int64) knowledge.Document {
	t.Helper()
	got, err := repo.GetDocument(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if (got.SourceBytes == nil) != (want == nil) || want != nil && *got.SourceBytes != *want {
		t.Fatalf("source bytes=%v, want %v", got.SourceBytes, want)
	}
	return got
}

func TestPostgresDocumentSourceBytesLegacyAndZero(t *testing.T) {
	repo, doc := sourceBytesPostgresFixture(t)
	if err := repo.CreateDocument(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	requireSourceBytes(t, repo, doc.ID, nil)
	// 重复迁移保留存量 NULL，不把未知容量冒充成零。
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireSourceBytes(t, repo, doc.ID, nil)
	zero := int64(0)
	doc.SourceBytes = &zero
	if err := repo.SaveDocumentDraft(t.Context(), doc, doc.DraftRevision); err != nil {
		t.Fatal(err)
	}
	saved := requireSourceBytes(t, repo, doc.ID, &zero)
	if saved.DraftRevision != 2 {
		t.Fatalf("draft revision=%d", saved.DraftRevision)
	}
	negative := int64(-1)
	saved.SourceBytes = &negative
	if err := repo.SaveDocumentDraft(t.Context(), saved, saved.DraftRevision); err == nil {
		t.Fatal("negative source bytes accepted")
	}
	requireSourceBytes(t, repo, doc.ID, &zero)
}

func TestPostgresDocumentSourceBytesBackfillCAS(t *testing.T) {
	repo, doc := sourceBytesPostgresFixture(t)
	if err := repo.CreateDocument(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	stale := []knowledge.Document{doc, doc, doc}
	stale[0].DraftRevision++
	stale[1].DraftSource.SHA256 = strings.Repeat("b", 64)
	stale[2].DraftSource.ObjectKey += "-changed"
	for _, snapshot := range stale {
		if err := repo.SetDocumentSourceBytes(t.Context(), snapshot, 99); err != nil {
			t.Fatal(err)
		}
		requireSourceBytes(t, repo, doc.ID, nil)
	}
	if err := repo.SetDocumentSourceBytes(t.Context(), doc, -1); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("negative backfill=%v", err)
	}
	zero := int64(0)
	if err := repo.SetDocumentSourceBytes(t.Context(), doc, zero); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetDocumentSourceBytes(t.Context(), doc, 99); err != nil {
		t.Fatal(err)
	}
	saved := requireSourceBytes(t, repo, doc.ID, &zero)
	if saved.DraftRevision != doc.DraftRevision || !saved.UpdatedAt.Equal(doc.UpdatedAt) {
		t.Fatalf("backfill changed business metadata: %+v", saved)
	}
}

func TestPostgresDocumentVersionStoresCurrentSourceBytes(t *testing.T) {
	repo, doc := sourceBytesPostgresFixture(t)
	size := int64(12)
	doc.SourceBytes = &size
	revision := knowledge.DocumentRevision{ID: uuid.NewString(), DocumentID: doc.ID, Path: doc.Path, Title: doc.Title, Kind: doc.Kind, ContentType: doc.ContentType, Source: doc.DraftSource, Status: "queued", PublishedBy: "owner", CreatedAt: doc.CreatedAt}
	if err := repo.SaveDocumentVersion(t.Context(), doc, &revision, 0, true); err != nil {
		t.Fatal(err)
	}
	requireSourceBytes(t, repo, doc.ID, &size)
	if _, err := knowledge.PoolForTest(repo).Exec(t.Context(), `UPDATE knowledge_control.documents SET pending_published_revision_id='' WHERE id=$1`, doc.ID); err != nil {
		t.Fatal(err)
	}
	updated := doc
	newSize := int64(42)
	updated.SourceBytes = &newSize
	updated.DraftSource.SHA256 = strings.Repeat("b", 64)
	revision.ID = uuid.NewString()
	revision.Source = updated.DraftSource
	if err := repo.SaveDocumentVersion(t.Context(), updated, &revision, 1, false); err != nil {
		t.Fatal(err)
	}
	// 旧对象的 HEAD 回调晚到，不能覆盖新原文对应的容量。
	if err := repo.SetDocumentSourceBytes(t.Context(), doc, size); err != nil {
		t.Fatal(err)
	}
	saved := requireSourceBytes(t, repo, doc.ID, &newSize)
	if saved.DraftRevision != 2 || saved.DraftSource.SHA256 != updated.DraftSource.SHA256 {
		t.Fatalf("current source=%+v", saved)
	}
}

func TestPostgresCurrentDocumentRevisionsIncludePendingOnlyForActiveBase(t *testing.T) {
	repo, doc := sourceBytesPostgresFixture(t)
	if err := repo.CreateDocument(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	for number, id := range []string{"published", "pending", "historical"} {
		_, err := knowledge.PoolForTest(repo).Exec(t.Context(), `INSERT INTO knowledge_control.document_revisions(`+knowledge.DocumentRevisionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'','queued','','owner',$10,NULL)`, id, doc.ID, number+1, doc.Path, doc.Title, doc.Kind, doc.ContentType, doc.DraftSource.ObjectKey, doc.DraftSource.SHA256, doc.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := knowledge.PoolForTest(repo).Exec(t.Context(), `UPDATE knowledge_control.documents SET published_revision_id='published',pending_published_revision_id='pending' WHERE id=$1`, doc.ID); err != nil {
		t.Fatal(err)
	}
	values, err := repo.ListCurrentDocumentRevisions(t.Context(), doc.KnowledgeBaseID)
	if err != nil || len(values) != 2 || values["published"].ID == "" || values["pending"].ID == "" {
		t.Fatalf("current revisions=%+v err=%v", values, err)
	}
	other, err := repo.ListCurrentDocumentRevisions(t.Context(), "other-base")
	if err != nil || len(other) != 0 {
		t.Fatalf("other base revisions=%+v err=%v", other, err)
	}
	doc.ArchivedAt = &doc.UpdatedAt
	if err = repo.ArchiveDocument(t.Context(), doc, 1); err != nil {
		t.Fatal(err)
	}
	values, err = repo.ListCurrentDocumentRevisions(t.Context(), doc.KnowledgeBaseID)
	if err != nil || len(values) != 0 {
		t.Fatalf("archived revisions=%+v err=%v", values, err)
	}
}
