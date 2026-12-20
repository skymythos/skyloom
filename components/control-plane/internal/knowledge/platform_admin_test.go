package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type platformAdminBackend struct {
	*documentWorkspaceTestBackend
	stats   atomic.Int32
	reads   atomic.Int32
	statErr error
}

func TestPlatformKnowledgeValidatesPaginationAndSortsFilteredMetadata(t *testing.T) {
	f := newPlatformAdminFixture(t)
	a := f.base(t, "alpha", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	b := f.base(t, "beta", "team-b", knowledge.KnowledgeScopeSelf, knowledge.KnowledgeBaseActive)
	f.article(t, a, "short", "text/plain", []byte("a"), true)
	f.article(t, b, "long", "text/plain", []byte("long"), true)
	f.article(t, b, "other", "text/plain", []byte("text"), true)
	for _, order := range []string{"bytes", "articles"} {
		values, total, err := f.service.PlatformBases(t.Context(), f.admin, knowledge.PlatformKnowledgeQuery{Sort: order, Page: 1, Size: 1})
		if err != nil || total != 2 || len(values) != 1 || values[0].KnowledgeBase.ID != b.ID {
			t.Fatalf("sort=%s values=%+v total=%d err=%v", order, values, total, err)
		}
	}
	values, total, err := f.service.PlatformBases(t.Context(), f.admin, knowledge.PlatformKnowledgeQuery{WorkspaceID: "team-a", Scope: "workspace", Sort: "name", Page: 1, Size: 5})
	if err != nil || total != 1 || values[0].KnowledgeBase.ID != a.ID {
		t.Fatalf("filter values=%+v total=%d err=%v", values, total, err)
	}
	for _, query := range []knowledge.PlatformKnowledgeQuery{{Page: 0, Size: 1}, {Page: 1, Size: 101}, {Page: 1, Size: 1, Query: strings.Repeat("x", 1001)}, {Page: 1, Size: 1, Scope: "invalid"}, {Page: 1, Size: 1, Sort: "invalid"}} {
		if _, _, err = f.service.PlatformBases(t.Context(), f.admin, query); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("query=%+v err=%v", query, err)
		}
	}
	empty, total, err := f.service.PlatformArticles(t.Context(), f.admin, a.ID, knowledge.PlatformKnowledgeQuery{Query: "missing", Sort: "bytes", Page: 1, Size: 1})
	if err != nil || total != 0 || len(empty) != 0 {
		t.Fatalf("empty=%+v total=%d err=%v", empty, total, err)
	}
	if _, err = f.service.PlatformBase(t.Context(), f.admin, "missing"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("missing base=%v", err)
	}
	if _, err = f.service.PlatformArticle(t.Context(), f.admin, a.ID, "missing"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("missing article=%v", err)
	}
}

func TestPlatformKnowledgeUnknownOrInvalidMetadataNeverBecomesZero(t *testing.T) {
	f := newPlatformAdminFixture(t)
	base := f.base(t, "base", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	doc := f.article(t, base, "article", "text/plain", []byte("body"), false)
	knowledge.SetBackend(f.service, &testBackend{})
	if _, err := f.service.PlatformOverview(t.Context(), f.admin); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("missing stat capability=%v", err)
	}
	knowledge.SetBackend(f.service, f.backend)
	doc.DraftSource.ObjectKey = "outside/knowledge/foreign/source"
	f.repository.SetDocumentRaw(doc)
	if _, err := f.service.PlatformOverview(t.Context(), f.admin); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("foreign source=%v", err)
	}
	negative := int64(-1)
	doc.SourceBytes = &negative
	f.repository.SetDocumentRaw(doc)
	if _, err := f.service.PlatformOverview(t.Context(), f.admin); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("negative size=%v", err)
	}
	known := int64(4)
	doc.SourceBytes = &known
	doc.DraftSource.ObjectKey = "org/" + base.OrganizationID + "/knowledge/" + doc.ID + "/missing"
	f.repository.SetDocumentRaw(doc)
	if _, err := f.service.PlatformArticle(t.Context(), f.admin, base.ID, doc.ID); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("missing original=%v", err)
	}
	doc.PendingPublishedRevisionID = "missing"
	f.repository.SetDocumentRaw(doc)
	if _, _, err := f.service.PlatformArticles(t.Context(), f.admin, base.ID, knowledge.PlatformKnowledgeQuery{Page: 1, Size: 5}); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("missing index revision=%v", err)
	}
}

func (b *platformAdminBackend) StatDocumentSource(_ context.Context, _ knowledge.BackendTarget, source knowledge.BackendSource) (int64, error) {
	b.stats.Add(1)
	if b.statErr != nil {
		return 0, b.statErr
	}
	value, ok := b.sources[source.ObjectKey]
	if !ok {
		return 0, knowledge.ErrNotFound
	}
	return int64(len(value)), nil
}

func (b *platformAdminBackend) ReadDocumentSource(ctx context.Context, target knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	b.reads.Add(1)
	return b.documentWorkspaceTestBackend.ReadDocumentSource(ctx, target, source)
}

type platformAdminFixture struct {
	service    *knowledge.Service
	repository *knowledgetest.MemoryRepository
	backend    *platformAdminBackend
	admin      knowledge.Principal
}

func newPlatformAdminFixture(t *testing.T) platformAdminFixture {
	t.Helper()
	repository := knowledgetest.NewMemoryRepository()
	backend := &platformAdminBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend()}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}, WorkspaceNames: func(context.Context) (map[string]string, error) {
		return map[string]string{"team-a": "研发团队", "team-b": "客户服务"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return platformAdminFixture{service, repository, backend, knowledge.Principal{SubjectID: "admin", SystemAdmin: true}}
}

func (f platformAdminFixture) base(t *testing.T, id, workspace string, scope knowledge.KnowledgeScope, status knowledge.KnowledgeBaseStatus) knowledge.KnowledgeBase {
	t.Helper()
	now := time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	value := knowledge.KnowledgeBase{ID: id, OrganizationID: "org-" + workspace, OwnerWorkspaceID: workspace, Scope: scope, OwnerSubjectID: "private-owner", Name: id, Status: status, CreatedAt: now, UpdatedAt: now, Revision: 1}
	if err := f.repository.CreateKnowledgeBase(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	return value
}

func (f platformAdminFixture) article(t *testing.T, base knowledge.KnowledgeBase, id, contentType string, content []byte, known bool) knowledge.Document {
	t.Helper()
	value := knowledge.Document{ID: id, KnowledgeBaseID: base.ID, Title: id, Path: id + ".md", Kind: knowledge.DocumentKindDocument, ContentType: contentType, SourceKind: knowledge.DocumentSourceManual, DraftRevision: 1, UpdatedAt: base.UpdatedAt}
	value.DraftSource = knowledge.BackendSource{ObjectKey: "org/" + base.OrganizationID + "/knowledge/" + id + "/current/source", ContentType: contentType}
	if known {
		size := int64(len(content))
		value.SourceBytes = &size
	}
	f.backend.sources[value.DraftSource.ObjectKey] = content
	if err := f.repository.CreateDocument(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestPlatformKnowledgeCountsAllActiveScopesWithoutDownloadingBodies(t *testing.T) {
	f := newPlatformAdminFixture(t)
	a := f.base(t, "engineering", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	b := f.base(t, "private", "team-b", knowledge.KnowledgeScopeSelf, knowledge.KnowledgeBaseActive)
	f.base(t, "empty", "team-b", knowledge.KnowledgeScopePublic, knowledge.KnowledgeBaseActive)
	c := f.base(t, "archived", "team-a", knowledge.KnowledgeScopePublic, knowledge.KnowledgeBaseArchived)
	f.article(t, a, "中文文章", "text/markdown", []byte("知识库"), true)
	f.article(t, b, "PDF", "application/pdf", []byte{'%', 'P', 'D', 'F', 0xff}, true)
	f.article(t, c, "archived-base-article", "text/plain", []byte("excluded"), true)
	attachment := f.article(t, a, "attachment", "image/png", []byte("excluded"), true)
	attachment.Kind = knowledge.DocumentKindAttachment
	f.repository.SetDocumentRaw(attachment)
	archived := f.article(t, a, "archived-article", "text/plain", []byte("excluded"), true)
	archived.ArchivedAt = &a.UpdatedAt
	f.repository.SetDocumentRaw(archived)
	result, err := f.service.PlatformOverview(t.Context(), f.admin)
	if err != nil || result.KnowledgeBaseCount != 3 || result.ArticleCount != 2 || result.ArticleBytes != 14 {
		t.Fatalf("overview=%+v err=%v", result, err)
	}
	if f.backend.stats.Load() != 0 || f.backend.reads.Load() != 0 {
		t.Fatalf("metadata overview performed source IO: stats=%d reads=%d", f.backend.stats.Load(), f.backend.reads.Load())
	}
	rows, total, err := f.service.PlatformBases(t.Context(), f.admin, knowledge.PlatformKnowledgeQuery{Query: "研发", Page: 1, Size: 5})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].KnowledgeBase.ID != a.ID || rows[0].ArticleBytes != 9 {
		t.Fatalf("rows=%+v total=%d err=%v", rows, total, err)
	}
}

func TestPlatformKnowledgeUnknownSizeUsesStatOnceAndPreservesDraftVersion(t *testing.T) {
	f := newPlatformAdminFixture(t)
	base := f.base(t, "legacy", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	document := f.article(t, base, "legacy-text", "text/plain", []byte("正文"), false)
	for range 2 {
		result, err := f.service.PlatformOverview(t.Context(), f.admin)
		if err != nil || result.ArticleBytes != 6 {
			t.Fatalf("overview=%+v err=%v", result, err)
		}
	}
	stored, err := f.repository.GetDocument(t.Context(), document.ID)
	if err != nil || stored.SourceBytes == nil || *stored.SourceBytes != 6 || stored.DraftRevision != document.DraftRevision || !stored.UpdatedAt.Equal(document.UpdatedAt) {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	if f.backend.stats.Load() != 1 || f.backend.reads.Load() != 0 {
		t.Fatalf("stat=%d reads=%d", f.backend.stats.Load(), f.backend.reads.Load())
	}
	text, err := f.service.PlatformArticle(t.Context(), f.admin, base.ID, document.ID)
	if err != nil || !text.PreviewAvailable || text.Content != "正文" || f.backend.reads.Load() != 1 {
		t.Fatalf("article=%+v reads=%d err=%v", text, f.backend.reads.Load(), err)
	}
}

func TestPlatformKnowledgeBinaryAndCrossBaseReads(t *testing.T) {
	f := newPlatformAdminFixture(t)
	a := f.base(t, "a", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	b := f.base(t, "b", "team-b", knowledge.KnowledgeScopeSelf, knowledge.KnowledgeBaseActive)
	document := f.article(t, a, "pdf", "application/pdf", []byte{0xff, 0x00, 0x01}, true)
	value, err := f.service.PlatformArticle(t.Context(), f.admin, a.ID, document.ID)
	if err != nil || value.PreviewAvailable || value.Content != "" || value.Bytes != 3 {
		t.Fatalf("binary=%+v err=%v", value, err)
	}
	content, err := f.service.PlatformArticleContent(t.Context(), f.admin, a.ID, document.ID)
	if err != nil || len(content.Content) != 3 || content.Content[0] != 0xff {
		t.Fatalf("content=%+v err=%v", content, err)
	}
	if _, err := f.service.PlatformArticle(t.Context(), f.admin, b.ID, document.ID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("foreign base err=%v", err)
	}
	if _, err := f.service.PlatformArticleContent(t.Context(), knowledge.Principal{SubjectID: "operations", PlatformOperator: true}, a.ID, document.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("operations content err=%v", err)
	}
}

func TestPlatformKnowledgeRejectsNonAdminAndUnknownSizeFailure(t *testing.T) {
	f := newPlatformAdminFixture(t)
	base := f.base(t, "private", "team-b", knowledge.KnowledgeScopeSelf, knowledge.KnowledgeBaseActive)
	f.article(t, base, "unreadable", "text/plain", []byte("body"), false)
	for _, principal := range []knowledge.Principal{{}, {SubjectID: "operator", PlatformOperator: true}, {SubjectID: "owner", WorkspaceAdminIDs: []string{"team-b"}}} {
		if _, err := f.service.PlatformOverview(t.Context(), principal); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("principal=%+v err=%v", principal, err)
		}
		if _, err := f.service.PlatformBase(t.Context(), principal, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("base principal=%+v err=%v", principal, err)
		}
	}
	f.backend.statErr = errors.New("source unavailable")
	if _, err := f.service.PlatformOverview(t.Context(), f.admin); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("source failure became success: %v", err)
	}
}

func TestPlatformKnowledgeListsSortPaginateAndProjectCurrentIndexState(t *testing.T) {
	f := newPlatformAdminFixture(t)
	base := f.base(t, "base", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	for _, id := range []string{"alpha", "beta", "gamma"} {
		f.article(t, base, id, "text/plain", []byte(id), true)
	}
	document, _ := f.repository.GetDocumentRaw("gamma")
	document.PendingPublishedRevisionID = "pending"
	f.repository.SetDocumentRaw(document)
	f.repository.SetDocumentRevisionRaw(knowledge.DocumentRevision{ID: "pending", DocumentID: document.ID, Status: "failed"})
	rows, total, err := f.service.PlatformArticles(t.Context(), f.admin, base.ID, knowledge.PlatformKnowledgeQuery{Sort: "name", Page: 2, Size: 1})
	if err != nil || total != 3 || len(rows) != 1 || rows[0].ID != "beta" || rows[0].IndexStatus != "unpublished" {
		t.Fatalf("rows=%+v total=%d err=%v", rows, total, err)
	}
	rows, total, err = f.service.PlatformArticles(t.Context(), f.admin, base.ID, knowledge.PlatformKnowledgeQuery{Query: "gamma", Page: 1, Size: 5})
	if err != nil || total != 1 || rows[0].IndexStatus != "failed" || f.backend.reads.Load() != 0 {
		t.Fatalf("rows=%+v total=%d reads=%d err=%v", rows, total, f.backend.reads.Load(), err)
	}
}
