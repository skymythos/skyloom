package knowledge_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type postgresPageDocument struct {
	id                  string
	path                string
	publishedRevisionID string
	revisionStatus      string
	archived            bool
}

func TestPostgresWorkspaceDocumentPaginationSnapshots(t *testing.T) {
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
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: newDocumentWorkspaceTestBackend(), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner, viewer, base := seedPostgresPageBase(t, repository)
	seedPostgresPageDocuments(t, pool, repository, base)
	assertPostgresPageMetadata(t, repository, base.ID)
	assertPostgresPageService(t, service, owner, viewer, base.ID)
}

func seedPostgresPageBase(t *testing.T, repository *knowledge.PostgresRepository) (knowledge.Principal, knowledge.Principal, knowledge.KnowledgeBase) {
	t.Helper()
	now := time.Now().UTC()
	base := knowledge.KnowledgeBase{ID: "page-base", OrganizationID: "page-org", OwnerWorkspaceID: "page-owner", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Paged", DraftBackendKBID: "page-draft", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "owner", CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	grant := knowledge.Grant{ID: "page-grant", KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "page-viewer", GrantedBy: "owner", GrantedAt: now}
	if err := repository.SaveGrant(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"page-org"}, WorkspaceIDs: []string{"page-owner"}, WorkspaceAdminIDs: []string{"page-owner"}, WorkspaceOrganizations: map[string]string{"page-owner": "page-org", "page-viewer": "page-org"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"page-org"}, WorkspaceIDs: []string{"page-viewer"}, WorkspaceOrganizations: map[string]string{"page-viewer": "page-org"}}
	return owner, viewer, base
}

func seedPostgresPageDocuments(t *testing.T, pool *pgxpool.Pool, repository *knowledge.PostgresRepository, base knowledge.KnowledgeBase) {
	t.Helper()
	now := time.Now().UTC()
	documents := []postgresPageDocument{
		{id: "page-doc-b", path: "b.md", publishedRevisionID: "page-rev-b", revisionStatus: "ready"},
		{id: "page-doc-a", path: "a.md", publishedRevisionID: "page-rev-a", revisionStatus: "ready"},
		{id: "page-doc-d", path: "d.md", publishedRevisionID: "page-rev-d", revisionStatus: "indexing"},
		{id: "page-doc-e", path: "e.md"},
		{id: "page-doc-c", path: "c.md", publishedRevisionID: "page-rev-c", revisionStatus: "ready"},
		{id: "page-doc-z", path: "zz.md", publishedRevisionID: "page-rev-z", revisionStatus: "ready", archived: true},
	}
	for _, item := range documents {
		source := knowledge.BackendSource{ObjectKey: "org/page/knowledge/" + item.id + "/source/a.md", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}
		document := knowledge.Document{ID: item.id, KnowledgeBaseID: base.ID, Path: item.path, Title: item.id, Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftSource: source, DraftRevision: 1, PublishedRevisionID: item.publishedRevisionID, CreatedBy: "owner", CreatedAt: now, UpdatedBy: "owner", UpdatedAt: now}
		if item.archived {
			document.ArchivedAt = &now
		}
		if err := repository.CreateDocument(t.Context(), document); err != nil {
			t.Fatal(err)
		}
		if item.publishedRevisionID == "" {
			continue
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO knowledge_control.document_revisions(`+knowledge.DocumentRevisionColumns+`) VALUES($1,$2,1,$3,$4,$5,$6,$7,$8,'',$9,'','owner',$10,NULL)`, item.publishedRevisionID, item.id, item.path, item.id, knowledge.DocumentKindDocument, "text/markdown", source.ObjectKey, source.SHA256, item.revisionStatus, now); err != nil {
			t.Fatal(err)
		}
	}
}

func assertPostgresPageMetadata(t *testing.T, repository *knowledge.PostgresRepository, baseID string) {
	t.Helper()
	documents, err := repository.ListWorkspaceDocuments(t.Context(), baseID)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(documents))
	for _, document := range documents {
		ids = append(ids, document.ID)
	}
	if got, want := strings.Join(ids, ","), "page-doc-a,page-doc-b,page-doc-c,page-doc-d,page-doc-e"; got != want {
		t.Fatalf("postgres document order=%q, want %q (archived excluded)", got, want)
	}
	revisions, err := repository.ListPublishedDocumentRevisions(t.Context(), baseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 4 || revisions["page-rev-a"].Status != "ready" || revisions["page-rev-d"].Status != "indexing" {
		t.Fatalf("postgres published revisions=%#v, want ready a-c and indexing d", revisions)
	}
	if _, archived := revisions["page-rev-z"]; archived {
		t.Fatalf("archived document leaked into published revisions")
	}
}

func assertPostgresPageService(t *testing.T, service *knowledge.Service, owner, viewer knowledge.Principal, baseID string) {
	t.Helper()
	assertPage := func(label string, principal knowledge.Principal, page, size, wantTotal int, wantIDs string) {
		values, total, err := service.ListWorkspaceDocumentsPage(t.Context(), principal, baseID, page, size)
		ids := make([]string, 0, len(values))
		for _, value := range values {
			ids = append(ids, value.ID)
		}
		if err != nil || total != wantTotal || strings.Join(ids, ",") != wantIDs {
			t.Fatalf("%s page=%q total=%d err=%v, want page=%q total=%d", label, strings.Join(ids, ","), total, err, wantIDs, wantTotal)
		}
	}
	assertPage("manager 1", owner, 1, 2, 5, "page-doc-a,page-doc-b")
	assertPage("manager 2", owner, 2, 2, 5, "page-doc-c,page-doc-d")
	assertPage("manager 3", owner, 3, 2, 5, "page-doc-e")
	assertPage("manager out of range", owner, 4, 2, 5, "")
	assertPage("reader 1", viewer, 1, 2, 5, "page-doc-a,page-doc-b")
	assertPage("reader 2", viewer, 2, 2, 5, "page-doc-c,page-doc-d")
	assertPage("reader 3", viewer, 3, 2, 5, "page-doc-e")
}
