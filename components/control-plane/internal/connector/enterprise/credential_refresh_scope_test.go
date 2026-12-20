package enterpriseconnector_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

// 缩权刷新仍返回有效 UAT，但实际授权中不再有旧文档读取 scope。
type scopeRefreshProvider struct {
	*refreshEntryProvider
	refreshErr  error
	fetches     atomic.Int32
	lists       atomic.Int32
	treeFetches atomic.Int32
}

func (p *scopeRefreshProvider) RefreshContentGrant(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
	if p.refreshErr != nil {
		return enterpriseconnector.GrantedCredential{}, p.refreshErr
	}
	grant, err := p.refreshEntryProvider.RefreshContentGrant(ctx, token)
	if err == nil {
		grant.Scopes = []string{"docx:document:readonly"}
	}
	return grant, err
}

func (p *scopeRefreshProvider) FetchDocument(ctx context.Context, grant enterpriseconnector.GrantedCredential, rawURL string) (enterpriseconnector.FetchedDocument, error) {
	p.fetches.Add(1)
	return p.refreshEntryProvider.FetchDocument(ctx, grant, rawURL)
}

func (p *scopeRefreshProvider) ListTree(ctx context.Context, grant enterpriseconnector.GrantedCredential, root string) ([]documentsync.ProviderDocument, string, error) {
	p.lists.Add(1)
	return p.refreshEntryProvider.ListTree(ctx, grant, root)
}

func (p *scopeRefreshProvider) FetchTreeDocument(ctx context.Context, grant enterpriseconnector.GrantedCredential, document documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	p.treeFetches.Add(1)
	return p.refreshEntryProvider.FetchTreeDocument(ctx, grant, document)
}

func installScopeRefreshProvider(t *testing.T, f refreshEntryFixture, refreshErr error) *scopeRefreshProvider {
	t.Helper()
	p := &scopeRefreshProvider{refreshEntryProvider: f.provider, refreshErr: refreshErr}
	for _, s := range []*enterpriseconnector.ServiceImpl{f.first, f.second} {
		if !s.ReplaceProviderForTest(t.Context(), f.connection.OrganizationID, f.connection.Provider, enterpriseconnector.PurposeContentGrant, p) {
			t.Fatal("managed provider unavailable")
		}
	}
	return p
}

func expireScopeFixture(t *testing.T, f refreshEntryFixture) {
	t.Helper()
	_, credential, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Minute)
	credential.ExpiresAt = &expired
	if err := f.repo.UpdateCredential(t.Context(), f.connection.ID, credential, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func treeScopeRoot(f refreshEntryFixture) documentsync.SourceRoot {
	return documentsync.SourceRoot{ID: "root-1", ConnectionID: f.connection.ID, Provider: "lark", WorkspaceID: "w1", ProjectID: "project-1", ExternalRootID: "https://tenant.feishu.cn/drive/folder/fld_root"}
}

func treeScopeDocument() documentsync.ProviderDocument {
	return documentsync.ProviderDocument{ExternalID: "doc-1", Name: "PRD", Path: "PRD.md", CanonicalURL: "https://tenant.feishu.cn/docx/doc-1"}
}

func TestPGShrunkRefreshBlocksNewLegacyDocumentReadsBeforeProvider(t *testing.T) {
	f := newRefreshEntryFixture(t, true)
	p := installScopeRefreshProvider(t, f, nil)
	request := enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: "https://tenant.feishu.cn/docx/doc-1"}
	if _, err := f.first.SyncURL(t.Context(), f.owner, request); err == nil {
		t.Fatal("refresh-triggering SyncURL unexpectedly succeeded after scope shrink")
	}
	connection, credential, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil || enterpriseconnector.HasScopes(connection.GrantedScopes, []string{"docs:document.content:read"}) || credential.Generation < 2 || f.provider.count() != 1 {
		t.Fatalf("scope refresh did not persist: connection=%+v generation=%d calls=%d err=%v", connection, credential.Generation, f.provider.count(), err)
	}
	if _, err := f.second.SyncURL(t.Context(), f.owner, request); !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("new SyncURL after scope shrink: %v", err)
	}
	if _, err := f.second.FetchTaskDocument(t.Context(), connectorbroker.FetchDocumentRequest{Grant: enterpriseconnector.ConnectorGrant(connection), URL: request.URL}); !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("new Task read after scope shrink: %v", err)
	}
	tree, err := enterpriseconnector.NewDocumentTreeProvider(f.second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tree.ListDocuments(t.Context(), documentsync.ListRequest{Root: treeScopeRoot(f)}); !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("new Tree List after scope shrink: %v", err)
	}
	if _, err := tree.FetchDocument(t.Context(), documentsync.FetchRequest{Root: treeScopeRoot(f), Document: treeScopeDocument()}); !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("new Tree Fetch after scope shrink: %v", err)
	}
	if p.fetches.Load() != 0 || p.lists.Load() != 0 || p.treeFetches.Load() != 0 || f.importer.count() != 0 {
		t.Fatalf("downstream called despite missing scope: fetch=%d list=%d treeFetch=%d import=%d", p.fetches.Load(), p.lists.Load(), p.treeFetches.Load(), f.importer.count())
	}
}

func TestPGTreeImportRechecksCredentialAfterFetch(t *testing.T) {
	for _, change := range []string{"current", "scope_shrink", "reauthorize", "revoke"} {
		t.Run(change, func(t *testing.T) {
			f := newRefreshEntryFixture(t, false)
			tree, err := enterpriseconnector.NewDocumentTreeProvider(f.first)
			if err != nil {
				t.Fatal(err)
			}
			content, err := tree.FetchDocument(t.Context(), documentsync.FetchRequest{Root: treeScopeRoot(f), Document: treeScopeDocument()})
			if err != nil || len(content.Body) == 0 {
				t.Fatalf("initial Tree Fetch failed: content=%+v err=%v", content, err)
			}
			switch change {
			case "scope_shrink":
				installScopeRefreshProvider(t, f, nil)
				expireScopeFixture(t, f)
				_, _ = f.second.SyncURL(t.Context(), f.owner, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: treeScopeDocument().CanonicalURL})
				current, _, getErr := f.repo.GetConnection(t.Context(), f.connection.ID)
				if getErr != nil || enterpriseconnector.HasScopes(current.GrantedScopes, []string{"docs:document.content:read"}) || f.provider.count() != 1 {
					t.Fatalf("other request did not shrink scope: %+v calls=%d err=%v", current, f.provider.count(), getErr)
				}
			case "reauthorize":
				installScopeRefreshProvider(t, f, enterpriseconnector.ErrAuthorization)
				expireScopeFixture(t, f)
				_, _ = f.second.SyncURL(t.Context(), f.owner, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: treeScopeDocument().CanonicalURL})
				_, current, getErr := f.repo.GetConnection(t.Context(), f.connection.ID)
				if getErr != nil || current.RefreshState != enterpriseconnector.RefreshReauthorize {
					t.Fatalf("other request did not enter reauthorize: %+v err=%v", current, getErr)
				}
			case "revoke":
				if err := f.repo.RevokeConnection(t.Context(), f.connection.ID, time.Now().UTC()); err != nil {
					t.Fatal(err)
				}
			}
			_, err = tree.Import(t.Context(), documentsync.ImportRequest{WorkspaceID: "w1", ProjectID: "project-1", Provider: "lark", ConnectionID: f.connection.ID, ExternalDocumentID: "doc-1", Name: "PRD", CanonicalURL: treeScopeDocument().CanonicalURL, MediaType: content.MediaType, Content: content.Body})
			if change == "current" {
				if err != nil || f.importer.count() != 1 {
					t.Fatalf("current authorized Import failed: err=%v imports=%d", err, f.importer.count())
				}
				return
			}
			if !errors.Is(err, documentsync.ErrAuthorization) || f.importer.count() != 0 {
				t.Fatalf("stale Fetch content imported after %s: err=%v imports=%d", change, err, f.importer.count())
			}
		})
	}
}
