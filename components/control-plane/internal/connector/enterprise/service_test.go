package enterpriseconnector_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
)

func TestServiceSeparatesLoginGrantAndSingleUseState(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{id: "lark"}
	service := newTestService(t, provider)
	redirect, err := service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark", ReturnTo: "/w/platform/tasks"})
	if err != nil {
		t.Fatal(err)
	}
	state := stateFromURL(t, redirect.URL)
	login, err := service.FinishLogin(t.Context(), enterpriseconnector.OAuthCallback{State: state, Code: "login-code"})
	if err != nil {
		t.Fatal(err)
	}
	if login.UserID != "user-external" || login.SessionToken == "" {
		t.Fatalf("login = %#v", login)
	}
	if _, err = service.FinishLogin(t.Context(), enterpriseconnector.OAuthCallback{State: state, Code: "login-code"}); err == nil {
		t.Fatal("consumed state accepted twice")
	}

	principal := enterpriseconnector.Principal{SubjectID: "user-external", WorkspaceIDs: []string{"payments"}}
	grant, err := service.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "payments", ReturnTo: "/w/payments/knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	if provider.last.Purpose != enterpriseconnector.PurposeContentGrant {
		t.Fatalf("purpose = %q", provider.last.Purpose)
	}
	connection, err := service.FinishContentGrant(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, grant.URL), Code: "content-code"})
	if err != nil {
		t.Fatal(err)
	}
	if connection.OwnerUserID != principal.SubjectID || connection.WorkspaceID != "payments" {
		t.Fatalf("connection = %#v", connection)
	}
}

func TestServiceSyncURLUsesOwnerGrantAndRecordsKnowledgeResult(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{id: "lark"}
	importer := &fakeImporter{result: enterpriseconnector.ImportExternalDocumentResult{Status: enterpriseconnector.SyncCreated, PageID: "page-1", Revision: 1}}
	repo := enterpriseconnectortest.NewMemoryRepository()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repo, Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: importer, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, WorkspaceAdminIDs: []string{"w1"}}
	redirect, err := service.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1", ReturnTo: "/w/w1/knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := service.FinishContentGrant(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, redirect.URL), Code: "content"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SyncURL(t.Context(), principal, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: connection.ID, URL: "https://example.test/docx/doc-123"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != enterpriseconnector.SyncCreated || importer.request.Source.ExternalDocumentID != "doc-123" || importer.request.ActorID != "u1" || importer.request.WorkspaceID != "w1" || !importer.request.IsWorkspaceAdmin || importer.request.Tenant != "tenant-1" || importer.request.Path != "external/lark/doc-123.md" {
		t.Fatalf("result=%#v request=%#v", result, importer.request)
	}
	if _, err = service.SyncURL(t.Context(), enterpriseconnector.Principal{SubjectID: "u2", WorkspaceIDs: []string{"w1"}, WorkspaceAdminIDs: []string{"w1"}}, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: connection.ID, URL: "https://example.test/docx/doc-123"}); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("owner check error = %v", err)
	}
	if _, err = service.SyncURL(t.Context(), enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}}, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: connection.ID, URL: "https://example.test/docx/doc-123"}); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("admin check error = %v", err)
	}
	if err = service.RevokeConnection(t.Context(), principal, connection.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SyncURL(t.Context(), principal, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: connection.ID, URL: "https://example.test/docx/doc-123"}); !errors.Is(err, enterpriseconnector.ErrConnectionRevoked) {
		t.Fatalf("revoked error = %v", err)
	}
}

func TestTaskDocumentGrantExposesNoCredentialAndFailsAfterRevoke(t *testing.T) {
	provider := &fakeProvider{id: "lark"}
	service := newTestService(t, provider)
	principal := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}}
	redirect, err := service.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1", ReturnTo: "/w/w1/connectors"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := service.FinishContentGrant(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, redirect.URL), Code: "content"})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := service.ResolveTaskGrant(t.Context(), connectorbroker.ResolveGrantRequest{OrganizationID: enterpriseconnector.DefaultOrganizationID, WorkspaceID: "w1", UserID: "u1", Provider: "lark"})
	if err != nil {
		t.Fatal(err)
	}
	if grant.ConnectionID != connection.ID || grant.Revision != 1 || grant.OwnerUserID != "u1" {
		t.Fatalf("grant = %#v", grant)
	}
	document, err := service.FetchTaskDocument(t.Context(), connectorbroker.FetchDocumentRequest{Grant: grant, URL: "https://tenant.feishu.cn/docx/doc-123"})
	if err != nil || document.Markdown != "# Document\n" {
		t.Fatalf("document=%#v error=%v", document, err)
	}
	if err = service.RevokeConnection(t.Context(), principal, connection.ID); err != nil {
		t.Fatal(err)
	}
	if err = service.ValidateTaskGrant(t.Context(), grant); !errors.Is(err, enterpriseconnector.ErrConnectionRevoked) {
		t.Fatalf("revoked grant error = %v", err)
	}
}

func TestExternalKnowledgePathRejectsAmbiguousDocumentIdentity(t *testing.T) {
	t.Parallel()
	if _, err := enterpriseconnector.ExternalKnowledgePath("lark", "../other"); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("error = %v", err)
	}
}

func TestBeginRejectsExternalReturnTo(t *testing.T) {
	t.Parallel()
	service := newTestService(t, &fakeProvider{id: "lark"})
	if _, err := service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark", ReturnTo: "https://attacker.example"}); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("error = %v", err)
	}
}

func TestArchivedOrganizationFailsClosedAtConnectorBoundary(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Providers: []enterpriseconnector.Provider{&fakeProvider{id: "lark"}}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}, BindingGuard: blockedOrganizationGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	statuses := service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID)
	if len(statuses) != len(enterpriseconnector.SupportedProviderDescriptors) {
		t.Fatalf("statuses=%#v", statuses)
	}
	for _, status := range statuses {
		if status.Enabled || status.LoginEnabled || status.ContentGrantEnabled || status.MessageEnabled {
			t.Fatalf("archived provider enabled: %#v", status)
		}
	}
	if _, err = service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "lark"}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("archived organization login error=%v", err)
	}
}

func TestAdminProviderConfigHotReloadsAndInvalidatesOutstandingAuthorization(t *testing.T) {
	t.Parallel()
	repository := enterpriseconnectortest.NewMemoryRepository()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Providers: nil, Issuer: fakeIssuer{}, Importer: &fakeImporter{result: enterpriseconnector.ImportExternalDocumentResult{Status: enterpriseconnector.SyncCreated}}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin-1", SystemAdmin: true}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "飞书 / Lark", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_app", ExternalTenantID: "tenant-a", PublicBaseURL: "https://fusion.example", LoginEnabled: true, ContentEnabled: false, AutoProvision: true}, AppSecret: new("app-secret"), ExpectedRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 1 || !saved.SecretConfigured || saved.LoginCallbackURL != "https://fusion.example/auth/enterprise/lark/callback" {
		t.Fatalf("saved = %#v", saved)
	}
	if _, err = service.ActivateProvider(t.Context(), admin, enterpriseconnector.ActivateProviderRequest{OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "lark", ExpectedRevision: 0}); err != nil {
		t.Fatal(err)
	}
	status := service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID)[0]
	if !status.Enabled || !status.LoginEnabled || status.ContentGrantEnabled {
		t.Fatalf("status = %#v", status)
	}
	redirect, err := service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark", ReturnTo: "/w/platform/tasks"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.BeginContentGrant(t.Context(), enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}}, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1", ReturnTo: "/w/w1/connectors"}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("content grant error = %v", err)
	}
	_, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "飞书 / Lark", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_app", ExternalTenantID: "tenant-a", PublicBaseURL: "https://fusion.example", LoginEnabled: false, ContentEnabled: true, AutoProvision: true}, ExpectedRevision: saved.Revision})
	if err != nil {
		t.Fatal(err)
	}
	status = service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID)[0]
	if !status.Enabled || status.LoginEnabled || !status.ContentGrantEnabled {
		t.Fatalf("updated status = %#v", status)
	}
	if _, err = service.FinishLogin(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, redirect.URL), Code: "old-code"}); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("old authorization error = %v", err)
	}
	if _, err = service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark", ReturnTo: "/w/platform/tasks"}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("disabled login error = %v", err)
	}
}

func TestProviderConfigAllowsHTTPPublicOrigin(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "飞书 / Lark", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_app", ExternalTenantID: "tenant-a", PublicBaseURL: "http://fusion.localhost/", LoginEnabled: true}, AppSecret: new("secret")})
	if err != nil {
		t.Fatal(err)
	}
	if saved.LoginCallbackURL != "http://fusion.localhost/auth/enterprise/lark/callback" {
		t.Fatalf("login callback = %q", saved.LoginCallbackURL)
	}
}

func TestLarkAndFeishuProviderConfigsAreIndependent(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	for _, config := range []enterpriseconnector.ProviderConfig{
		{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "lark-app", ExternalTenantID: "lark-tenant", PublicBaseURL: "https://fusion.example", LoginEnabled: true},
		{ID: "feishu", Name: "飞书", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "feishu-app", ExternalTenantID: "feishu-tenant", PublicBaseURL: "https://fusion.example", ContentEnabled: true},
	} {
		if _, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: config, AppSecret: new(config.ID + "-secret")}); err != nil {
			t.Fatalf("save %s: %v", config.ID, err)
		}
	}
	configs, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 2 || configs[0].ID != "feishu" || configs[0].LoginCallbackURL != "https://fusion.example/auth/enterprise/feishu/callback" || configs[1].ID != "lark" || configs[1].LoginCallbackURL != "https://fusion.example/auth/enterprise/lark/callback" {
		t.Fatalf("configs = %#v", configs)
	}
}

func TestProviderConfigRequiresSystemAdminAndCAS(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	request := enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "cli_app", ExternalTenantID: "tenant-a", PublicBaseURL: "https://fusion.example", LoginEnabled: true}, AppSecret: new("secret")}
	if _, err = service.SaveProviderConfig(t.Context(), enterpriseconnector.Principal{SubjectID: "member"}, request); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("member error = %v", err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	saved, err := service.SaveProviderConfig(t.Context(), admin, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveProviderConfig(t.Context(), admin, request); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	configs, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID)
	if err != nil || len(configs) != 1 || configs[0].Revision != saved.Revision || !configs[0].SecretConfigured {
		t.Fatalf("configs=%#v error=%v", configs, err)
	}
}

func TestBootstrapProviderConfigNeverOverwritesAdminRevision(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	request := enterpriseconnector.BootstrapProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "env-app", PublicBaseURL: "https://env.example", LoginEnabled: true}, AppSecret: "env-secret", UpdatedBy: "environment"}
	first, created, err := service.BootstrapProviderConfig(t.Context(), request)
	if err != nil || !created || first.Revision != 1 || first.ExternalTenantID != "tenant-env-app" {
		t.Fatalf("first=%#v created=%v error=%v", first, created, err)
	}
	request.Config.AppID = "must-not-overwrite"
	second, created, err := service.BootstrapProviderConfig(t.Context(), request)
	if err != nil || created || second.AppID != "env-app" || second.Revision != 1 {
		t.Fatalf("second=%#v created=%v error=%v", second, created, err)
	}
}

func TestOpenRestoresPersistedProviderRuntime(t *testing.T) {
	t.Parallel()
	repository := enterpriseconnectortest.NewMemoryRepository()
	first, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = first.BootstrapProviderConfig(t.Context(), enterpriseconnector.BootstrapProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "env-app", PublicBaseURL: "https://fusion.example", LoginEnabled: true}, AppSecret: "env-secret"})
	if err != nil {
		t.Fatal(err)
	}
	restored, err := enterpriseconnector.Open(t.Context(), enterpriseconnector.Config{Repository: repository, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := restored.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark", ReturnTo: "/w/platform/tasks"})
	if err != nil || !strings.HasPrefix(redirect.URL, "https://accounts.larksuite.com/") {
		t.Fatalf("redirect=%#v error=%v", redirect, err)
	}
}

func TestDynamicRuntimeScopesIdentityConnectionIDToOrganization(t *testing.T) {
	t.Parallel()
	runtime, err := enterpriseconnector.RuntimeForConfig(enterpriseconnector.ProviderConfig{ID: "lark", Region: enterpriseconnector.ProviderRegionFeishu}, "", 7)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.ConnectionIDForTest() != enterpriseconnector.DefaultOrganizationID+":lark" {
		t.Fatalf("connection id = %q", runtime.ConnectionIDForTest())
	}
}

func TestSyncRefreshesExpiredContentCredential(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{id: "lark"}
	repository := enterpriseconnectortest.NewMemoryRepository()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: &fakeImporter{result: enterpriseconnector.ImportExternalDocumentResult{Status: enterpriseconnector.SyncCreated}}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, WorkspaceAdminIDs: []string{"w1"}}
	redirect, err := service.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1", ReturnTo: "/w/w1/knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := service.FinishContentGrant(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, redirect.URL), Code: "content"})
	if err != nil {
		t.Fatal(err)
	}
	_, credential, err := repository.GetConnection(t.Context(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Minute)
	credential.ExpiresAt = &expired
	if err = repository.UpdateCredential(t.Context(), connection.ID, credential, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SyncURL(t.Context(), principal, enterpriseconnector.SyncURLRequest{ProjectID: "project-1", ConnectionID: connection.ID, URL: "https://tenant.feishu.cn/docx/doc-123"}); err != nil {
		t.Fatal(err)
	}
	if provider.refreshCalls != 1 {
		t.Fatalf("refresh calls=%d", provider.refreshCalls)
	}
}

func newTestService(t *testing.T, provider enterpriseconnector.Provider) enterpriseconnector.Service {
	t.Helper()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: &fakeImporter{result: enterpriseconnector.ImportExternalDocumentResult{Status: enterpriseconnector.SyncCreated}}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func stateFromURL(t *testing.T, raw string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		t.Fatalf("no state in %q", raw)
	}
	return state
}

type fakeProvider struct {
	id           string
	last         enterpriseconnector.AuthorizationRequest
	refreshCalls int
}

func (p *fakeProvider) ID() string { return p.id }
func (p *fakeProvider) RedirectURI(enterpriseconnector.Purpose) string {
	return "https://fusion.test/callback"
}
func (p *fakeProvider) AuthorizationURL(_ context.Context, request enterpriseconnector.AuthorizationRequest) (string, error) {
	p.last = request
	return "https://provider.test/authorize?state=" + url.QueryEscape(request.State), nil
}
func (p *fakeProvider) ExchangeLogin(_ context.Context, code, verifier, nonce string) (enterpriseconnector.ExternalIdentity, error) {
	if code == "" || verifier == "" || nonce == "" {
		return enterpriseconnector.ExternalIdentity{}, enterpriseconnector.ErrAuthorization
	}
	return enterpriseconnector.ExternalIdentity{Provider: p.id, Issuer: "https://provider.test", Subject: "external-subject", Email: "a@example.test"}, nil
}
func (p *fakeProvider) ExchangeContentGrant(_ context.Context, code, verifier string) (enterpriseconnector.GrantedCredential, error) {
	if code == "" || verifier == "" {
		return enterpriseconnector.GrantedCredential{}, enterpriseconnector.ErrAuthorization
	}
	until := time.Now().UTC().Add(time.Hour)
	return enterpriseconnector.GrantedCredential{AccessToken: "access-token", RefreshToken: "refresh-token", ExpiresAt: &until, Scopes: []string{"docs:document.content:read"}, TenantID: "tenant-1"}, nil
}
func (p *fakeProvider) RefreshContentGrant(_ context.Context, refreshToken string) (enterpriseconnector.GrantedCredential, error) {
	if refreshToken == "" {
		return enterpriseconnector.GrantedCredential{}, enterpriseconnector.ErrAuthorization
	}
	p.refreshCalls++
	until := time.Now().UTC().Add(time.Hour)
	return enterpriseconnector.GrantedCredential{AccessToken: "access-token", RefreshToken: "rotated-refresh-token", ExpiresAt: &until, Scopes: []string{"docs:document.content:read"}, TenantID: "tenant-1"}, nil
}
func (p *fakeProvider) FetchDocument(_ context.Context, credential enterpriseconnector.GrantedCredential, rawURL string) (enterpriseconnector.FetchedDocument, error) {
	if credential.AccessToken != "access-token" {
		return enterpriseconnector.FetchedDocument{}, enterpriseconnector.ErrAuthorization
	}
	return enterpriseconnector.FetchedDocument{Ref: enterpriseconnector.ExternalDocumentRef{Provider: p.id, ExternalDocumentID: "doc-123", CanonicalURL: rawURL, ExternalRevision: "v1"}, Title: "Document", Markdown: "# Document\n"}, nil
}

type fakeIssuer struct{}

type blockedOrganizationGuard struct{}

func (blockedOrganizationGuard) CanUseOrganization(context.Context, string) error {
	return enterpriseconnector.ErrForbidden
}

func (blockedOrganizationGuard) CanSwitchProvider(context.Context, string, string, string) error {
	return enterpriseconnector.ErrForbidden
}

func (fakeIssuer) IssueExternalLogin(_ context.Context, identity enterpriseconnector.ExternalIdentity) (enterpriseconnector.LoginOutcome, error) {
	if identity.Subject == "" {
		return enterpriseconnector.LoginOutcome{}, enterpriseconnector.ErrAuthorization
	}
	return enterpriseconnector.LoginOutcome{SessionToken: "session", UserID: "user-external", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

type fakeImporter struct {
	request enterpriseconnector.ImportExternalDocumentRequest
	result  enterpriseconnector.ImportExternalDocumentResult
}

func (f *fakeImporter) ImportExternalDocument(_ context.Context, request enterpriseconnector.ImportExternalDocumentRequest) (enterpriseconnector.ImportExternalDocumentResult, error) {
	f.request = request
	return f.result, nil
}

type testCipher struct{}

func (testCipher) Version() string { return "test-v1" }
func (testCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	return base64.RawStdEncoding.EncodeToString(append(append([]byte(nil), aad...), plaintext...)), nil
}
func (testCipher) Unwrap(_ context.Context, version, ciphertext string, aad []byte) ([]byte, error) {
	if version != "test-v1" {
		return nil, enterpriseconnector.ErrAuthorization
	}
	decoded, err := base64.RawStdEncoding.DecodeString(ciphertext)
	if err != nil || !strings.HasPrefix(string(decoded), string(aad)) {
		return nil, enterpriseconnector.ErrAuthorization
	}
	return decoded[len(aad):], nil
}

// 只开消息通道、不接管 SSO 的组织，群绑定前置条件必须显示为就绪。
func TestMessageOnlyProviderReportsMessageEnabledWithoutActivation(t *testing.T) {
	t.Parallel()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin-1", SystemAdmin: true}
	if _, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "feishu", Name: "飞书", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_app", PublicBaseURL: "https://fusion.example", MessageEnabled: true}, AppSecret: new("app-secret"), ExpectedRevision: 0}); err != nil {
		t.Fatal(err)
	}
	var status enterpriseconnector.ProviderStatus
	for _, value := range service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID) {
		if value.ID == "feishu" {
			status = value
		}
	}
	if status.Active || status.LoginEnabled || status.ContentGrantEnabled {
		t.Fatalf("message-only provider must not claim SSO: %#v", status)
	}
	if !status.MessageEnabled || !status.Enabled {
		t.Fatalf("message channel must be reported: %#v", status)
	}
}

// 首次开户需要邮箱；验证由持久配置装配的授权 URL，防止适配器夹具掩盖漏申权限。
func TestConfiguredLoginRequestsEmailOnlyForAutoProvision(t *testing.T) {
	for _, provider := range []string{"feishu", "lark"} {
		for _, autoProvision := range []bool{false, true} {
			config := enterpriseconnector.ProviderConfig{ID: provider, AppID: "app", LoginEnabled: true, ContentEnabled: true, AutoProvision: autoProvision, LoginCallbackURL: "https://fusion.test/callback"}
			runtime, err := enterpriseconnector.RuntimeForConfig(config, "secret", 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, purpose := range []enterpriseconnector.Purpose{enterpriseconnector.PurposeLogin, enterpriseconnector.PurposeContentGrant} {
				raw, err := runtime.ProviderForTest().AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: purpose, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: enterpriseconnector.ProviderRedirectURI(runtime.ProviderForTest(), purpose)})
				if err != nil {
					t.Fatal(err)
				}
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				hasEmail := strings.Contains(u.Query().Get("scope"), "contact:user.email:readonly")
				if hasEmail != (autoProvision && purpose == enterpriseconnector.PurposeLogin) {
					t.Fatalf("provider=%s auto=%t purpose=%s emailScope=%t", provider, autoProvision, purpose, hasEmail)
				}
			}
		}
	}
}
