package enterpriseconnector_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 两个 service 各持自己的运行时，但共享一份 PostgreSQL 凭据和真实刷新围栏。
type refreshEntryFixture struct {
	repo       *enterpriseconnector.PostgresRepository
	first      *enterpriseconnector.ServiceImpl
	second     *enterpriseconnector.ServiceImpl
	provider   *refreshEntryProvider
	importer   *refreshEntryImporter
	owner      enterpriseconnector.Principal
	connection enterpriseconnector.ContentConnection
}

type refreshEntryProvider struct {
	*fakeProvider
	mu             sync.Mutex
	refreshCalls   int
	refreshEntered chan struct{}
	refreshRelease chan struct{}
	fetchEntered   chan struct{}
	fetchRelease   chan struct{}
	treeEntered    chan struct{}
	treeRelease    chan struct{}
}

func (p *refreshEntryProvider) RefreshContentGrant(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
	p.mu.Lock()
	p.refreshCalls++
	p.mu.Unlock()
	if token != "old-refresh" {
		return enterpriseconnector.GrantedCredential{}, enterpriseconnector.ErrAuthorization
	}
	if p.refreshEntered != nil {
		select {
		case p.refreshEntered <- struct{}{}:
		default:
		}
	}
	if p.refreshRelease != nil {
		select {
		case <-p.refreshRelease:
		case <-ctx.Done():
			return enterpriseconnector.GrantedCredential{}, ctx.Err()
		}
	}
	expires := time.Now().UTC().Add(time.Hour)
	return enterpriseconnector.GrantedCredential{AccessToken: "fresh-access", RefreshToken: "new-refresh", ExpiresAt: &expires, TenantID: "tenant-a", Subject: "ou_u1"}, nil
}

func (p *refreshEntryProvider) FetchDocument(ctx context.Context, grant enterpriseconnector.GrantedCredential, rawURL string) (enterpriseconnector.FetchedDocument, error) {
	if grant.AccessToken != "fresh-access" && grant.AccessToken != "active-access" {
		return enterpriseconnector.FetchedDocument{}, enterpriseconnector.ErrAuthorization
	}
	if p.fetchEntered != nil {
		select {
		case p.fetchEntered <- struct{}{}:
		default:
		}
	}
	if p.fetchRelease != nil {
		select {
		case <-p.fetchRelease:
		case <-ctx.Done():
			return enterpriseconnector.FetchedDocument{}, ctx.Err()
		}
	}
	return enterpriseconnector.FetchedDocument{Ref: enterpriseconnector.ExternalDocumentRef{Provider: "lark", ExternalDocumentID: "doc-1", CanonicalURL: rawURL, ExternalRevision: "v1"}, Title: "PRD", Markdown: "# private document\n"}, nil
}

func (p *refreshEntryProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refreshCalls
}

func (p *refreshEntryProvider) waitTree(ctx context.Context) error {
	if p.treeEntered != nil {
		select {
		case p.treeEntered <- struct{}{}:
		default:
		}
	}
	if p.treeRelease != nil {
		select {
		case <-p.treeRelease:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (p *refreshEntryProvider) ListTree(ctx context.Context, grant enterpriseconnector.GrantedCredential, _ string) ([]documentsync.ProviderDocument, string, error) {
	if grant.AccessToken != "active-access" {
		return nil, "", enterpriseconnector.ErrAuthorization
	}
	if err := p.waitTree(ctx); err != nil {
		return nil, "", err
	}
	return []documentsync.ProviderDocument{{ExternalID: "doc-1", Name: "PRD", Path: "PRD.md", CanonicalURL: "https://tenant.feishu.cn/docx/doc-1"}}, "v1", nil
}

func (p *refreshEntryProvider) FetchTreeDocument(ctx context.Context, grant enterpriseconnector.GrantedCredential, _ documentsync.ProviderDocument) (documentsync.ProviderContent, error) {
	if grant.AccessToken != "active-access" {
		return documentsync.ProviderContent{}, enterpriseconnector.ErrAuthorization
	}
	if err := p.waitTree(ctx); err != nil {
		return documentsync.ProviderContent{}, err
	}
	return documentsync.ProviderContent{Body: []byte("# private document\n"), MediaType: "text/markdown"}, nil
}

type refreshEntryImporter struct {
	mu    sync.Mutex
	calls int
}

func (i *refreshEntryImporter) ImportExternalDocument(context.Context, enterpriseconnector.ImportExternalDocumentRequest) (enterpriseconnector.ImportExternalDocumentResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.calls++
	return enterpriseconnector.ImportExternalDocumentResult{Status: enterpriseconnector.SyncCreated, PageID: "page-1", Revision: 1}, nil
}

func (i *refreshEntryImporter) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.calls
}

func newRefreshEntryFixture(t *testing.T, expired bool) refreshEntryFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	operations := []string{"docx:document:readonly"}
	config := enterpriseconnector.ProviderConfig{OrganizationID: enterpriseconnector.DefaultOrganizationID, ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "app-a", ExternalTenantID: "tenant-a", PublicBaseURL: "https://fusion.example", ContentEnabled: true, LarkCLIEnabled: true, UpdatedBy: "admin", UpdatedAt: time.Now().UTC()}
	stored, err := repo.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveOrganizationIMPolicy(t.Context(), enterpriseconnector.OrganizationIMPolicy{OrganizationID: enterpriseconnector.DefaultOrganizationID, ActiveProvider: "lark", UpdatedBy: "test"}, 0); err != nil {
		t.Fatal(err)
	}
	provider := &refreshEntryProvider{fakeProvider: &fakeProvider{id: "lark"}}
	importer := &refreshEntryImporter{}
	makeService := func() *enterpriseconnector.ServiceImpl {
		opened, openErr := enterpriseconnector.New(enterpriseconnector.Config{Repository: repo, Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: importer, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
		if openErr != nil {
			t.Fatal(openErr)
		}
		value := opened.(*enterpriseconnector.ServiceImpl)
		value.StoreRuntimeForTest(enterpriseconnector.DefaultOrganizationID, "lark", enterpriseconnector.TestRuntimeConfig{Provider: provider, Revision: stored.Config.Revision, ContentEnabled: true, AppID: "app-a", ExternalTenantID: "tenant-a", LarkCLIEnabled: true, Managed: true})
		return value
	}
	first, second := makeService(), makeService()
	expires := time.Now().UTC().Add(time.Hour)
	access := "active-access"
	if expired {
		expires = time.Now().UTC().Add(-time.Minute)
		access = "old-access"
	}
	connection := enterpriseconnector.ContentConnection{ID: "connection-1", OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "lark", WorkspaceID: "w1", OwnerUserID: "u1", ExternalTenantID: "tenant-a", AppID: "app-a", ExternalSubject: "ou_u1", GrantedScopes: append([]string{"docs:document.content:read", "offline_access", "contact:user.base:readonly"}, operations...), Status: enterpriseconnector.ConnectionActive, ExpiresAt: &expires, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), Revision: 1}
	wrapped, err := first.WrapForTest(t.Context(), []byte(access+"\nold-refresh"), []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveConnection(t.Context(), connection, enterpriseconnector.ConnectionCredential{ConnectionID: connection.ID, Token: wrapped, ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	owner := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, WorkspaceAdminIDs: []string{"w1"}, WorkspaceOrganizations: map[string]string{"w1": enterpriseconnector.DefaultOrganizationID}}
	return refreshEntryFixture{repo: repo, first: first, second: second, provider: provider, importer: importer, owner: owner, connection: connection}
}

func TestPGOneLarkRefreshAcrossReadTaskAndSync(t *testing.T) {
	f := newRefreshEntryFixture(t, true)
	f.provider.refreshEntered = make(chan struct{}, 1)
	f.provider.refreshRelease = make(chan struct{})
	grant := enterpriseconnector.ConnectorGrant(f.connection)
	results := make(chan error, 3)
	go func() {
		results <- f.first.WithLarkCLICredential(t.Context(), f.owner, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: f.connection.ID}, func(access enterpriseconnector.LarkCLIAccess) error {
			if access.UserAccessToken != "fresh-access" {
				return enterpriseconnector.ErrAuthorization
			}
			return nil
		})
	}()
	select {
	case <-f.provider.refreshEntered:
	case err := <-results:
		t.Fatalf("refresh entry returned before provider call: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no refresh claim reached provider")
	}
	go func() {
		_, err := f.second.FetchTaskDocument(t.Context(), connectorbroker.FetchDocumentRequest{Grant: grant, URL: "https://tenant.feishu.cn/docx/doc-1"})
		results <- err
	}()
	go func() {
		_, err := f.first.SyncURL(t.Context(), f.owner, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: "https://tenant.feishu.cn/docx/doc-1"})
		results <- err
	}()
	close(f.provider.refreshRelease)
	for range 3 {
		if err := <-results; err != nil {
			t.Fatalf("cross-entry refresh failed: %v", err)
		}
	}
	if got := f.provider.count(); got != 1 {
		t.Fatalf("provider refresh calls=%d", got)
	}
	if got := f.importer.count(); got != 1 {
		t.Fatalf("sync imports=%d", got)
	}
	current, credential, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil || current.Revision != grant.Revision || credential.Generation != 2 {
		t.Fatalf("refresh changed grant authority: connection=%+v credential=%+v err=%v", current, credential, err)
	}
	if err := f.second.ValidateTaskGrant(t.Context(), grant); err != nil {
		t.Fatalf("original task grant invalidated by token rotation: %v", err)
	}
}

func TestPGRevokeDuringProviderReadSuppressesTaskAndSyncResults(t *testing.T) {
	for _, entry := range []string{"task", "sync"} {
		t.Run(entry, func(t *testing.T) {
			f := newRefreshEntryFixture(t, false)
			f.provider.fetchEntered = make(chan struct{}, 1)
			f.provider.fetchRelease = make(chan struct{})
			result := make(chan error, 1)
			go func() {
				if entry == "task" {
					_, err := f.first.FetchTaskDocument(t.Context(), connectorbroker.FetchDocumentRequest{Grant: enterpriseconnector.ConnectorGrant(f.connection), URL: "https://tenant.feishu.cn/docx/doc-1"})
					result <- err
					return
				}
				_, err := f.second.SyncURL(t.Context(), f.owner, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: "https://tenant.feishu.cn/docx/doc-1"})
				result <- err
			}()
			select {
			case <-f.provider.fetchEntered:
			case err := <-result:
				t.Fatalf("provider read returned before fetch: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("provider fetch did not start")
			}
			if err := f.repo.RevokeConnection(t.Context(), f.connection.ID, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			close(f.provider.fetchRelease)
			if err := <-result; !errors.Is(err, enterpriseconnector.ErrConnectionRevoked) && !errors.Is(err, enterpriseconnector.ErrAuthorization) {
				t.Fatalf("revoked provider result escaped: %v", err)
			}
			if got := f.importer.count(); got != 0 {
				t.Fatalf("revoked content imported: %d", got)
			}
		})
	}
}

func TestPGOtherServiceConfigChangeSuppressesReadAndSyncResults(t *testing.T) {
	f := newRefreshEntryFixture(t, false)
	f.provider.fetchEntered = make(chan struct{}, 1)
	f.provider.fetchRelease = make(chan struct{})
	readEntered := make(chan struct{}, 1)
	readRelease := make(chan struct{})
	readResult, syncResult := make(chan error, 1), make(chan error, 1)
	go func() {
		readResult <- f.first.WithLarkCLICredential(t.Context(), f.owner, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: f.connection.ID}, func(enterpriseconnector.LarkCLIAccess) error {
			readEntered <- struct{}{}
			<-readRelease
			return nil
		})
	}()
	go func() {
		_, err := f.second.SyncURL(t.Context(), f.owner, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: f.connection.ID, URL: "https://tenant.feishu.cn/docx/doc-1"})
		syncResult <- err
	}()
	select {
	case <-readEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("Lark read callback did not start")
	}
	select {
	case <-f.provider.fetchEntered:
	case err := <-syncResult:
		t.Fatalf("SyncURL returned before fetch: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("SyncURL provider fetch did not start")
	}
	current, err := f.repo.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "lark")
	if err != nil {
		t.Fatal(err)
	}
	current.Config.ContentEnabled = false
	if _, err := f.repo.SaveProviderConfig(t.Context(), current, nil, current.Config.Revision); err != nil {
		t.Fatal(err)
	}
	// 两个 service 的 runtime cache 保持旧值；必须以当前数据库配置拒绝旧结果。
	close(readRelease)
	close(f.provider.fetchRelease)
	if err := <-readResult; !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("stale Lark read returned success: %v", err)
	}
	if err := <-syncResult; !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("stale SyncURL returned success: %v", err)
	}
	if got := f.importer.count(); got != 0 {
		t.Fatalf("disabled provider imported content: %d", got)
	}
}

func TestPGTreeReadDropsRevokedProviderResult(t *testing.T) {
	for _, entry := range []string{"list", "fetch"} {
		t.Run(entry, func(t *testing.T) {
			f := newRefreshEntryFixture(t, false)
			f.provider.treeEntered = make(chan struct{}, 1)
			f.provider.treeRelease = make(chan struct{})
			tree, err := enterpriseconnector.NewDocumentTreeProvider(f.first)
			if err != nil {
				t.Fatal(err)
			}
			root := documentsync.SourceRoot{ID: "root-1", ConnectionID: f.connection.ID, Provider: "lark", WorkspaceID: "w1", ProjectID: "project-1", ExternalRootID: "https://tenant.feishu.cn/drive/folder/fld_root"}
			result := make(chan error, 1)
			go func() {
				if entry == "list" {
					page, listErr := tree.ListDocuments(t.Context(), documentsync.ListRequest{Root: root})
					if listErr == nil && len(page.Documents) != 0 {
						result <- errors.New("revoked tree list returned documents")
						return
					}
					result <- listErr
					return
				}
				content, fetchErr := tree.FetchDocument(t.Context(), documentsync.FetchRequest{Root: root, Document: documentsync.ProviderDocument{ExternalID: "doc-1", Name: "PRD", Path: "PRD.md"}})
				if fetchErr == nil && len(content.Body) != 0 {
					result <- errors.New("revoked tree fetch returned content")
					return
				}
				result <- fetchErr
			}()
			select {
			case <-f.provider.treeEntered:
			case err := <-result:
				t.Fatalf("tree read returned before provider: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("tree provider read did not start")
			}
			if err := f.repo.RevokeConnection(t.Context(), f.connection.ID, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			close(f.provider.treeRelease)
			if err := <-result; !errors.Is(err, documentsync.ErrAuthorization) {
				t.Fatalf("revoked tree result escaped: %v", err)
			}
		})
	}
}

func TestPGTreeImportRejectsDisabledProvider(t *testing.T) {
	f := newRefreshEntryFixture(t, false)
	tree, err := enterpriseconnector.NewDocumentTreeProvider(f.first)
	if err != nil {
		t.Fatal(err)
	}
	current, err := f.repo.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "lark")
	if err != nil {
		t.Fatal(err)
	}
	current.Config.ContentEnabled = false
	if _, err := f.repo.SaveProviderConfig(t.Context(), current, nil, current.Config.Revision); err != nil {
		t.Fatal(err)
	}
	_, err = tree.Import(t.Context(), documentsync.ImportRequest{WorkspaceID: "w1", ProjectID: "project-1", Provider: "lark", ConnectionID: f.connection.ID, ExternalDocumentID: "doc-1", Name: "PRD", Content: []byte("# private document\n")})
	if !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("disabled provider imported content: %v", err)
	}
	if got := f.importer.count(); got != 0 {
		t.Fatalf("disabled provider importer calls=%d", got)
	}
}
