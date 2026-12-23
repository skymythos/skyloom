package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"testing"
	"time"
)

func larkContentFixture(t *testing.T) (*enterpriseconnector.ServiceImpl, *enterpriseconnectortest.MemoryRepository, enterpriseconnector.Principal, enterpriseconnector.ContentConnection) {
	t.Helper()
	repo := enterpriseconnectortest.NewMemoryRepository()
	s := enterpriseconnector.NewServiceForTest(repo, testCipher{}, func() time.Time { return time.Now().UTC() })
	config := enterpriseconnector.ProviderConfig{OrganizationID: enterpriseconnector.DefaultOrganizationID, ID: "lark", AppID: "app-a", ExternalTenantID: "tenant-a", ContentEnabled: true, LarkCLIEnabled: true, Revision: 1}
	if _, err := repo.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, nil, 0); err != nil {
		t.Fatal(err)
	}
	expires := s.NowForTest().Add(time.Hour)
	connection := enterpriseconnector.ContentConnection{ID: "conn-a", OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "lark", WorkspaceID: "w1", OwnerUserID: "u1", ExternalTenantID: "tenant-a", AppID: "app-a", ExternalSubject: "ou_u1", GrantedScopes: []string{"docs:document.content:read", "offline_access", "contact:user.base:readonly", "docx:document:readonly"}, Status: enterpriseconnector.ConnectionActive, ExpiresAt: &expires, Revision: 1}
	wrapped, err := s.WrapForTest(t.Context(), []byte("user-token\nrefresh-token"), []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveConnection(t.Context(), connection, enterpriseconnector.ConnectionCredential{ConnectionID: connection.ID, Token: wrapped, ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	principal := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, WorkspaceOrganizations: map[string]string{"w1": enterpriseconnector.DefaultOrganizationID}}
	return s, repo, principal, connection
}

func TestLarkCLIAuthorityRejectsProvenanceRevocationAndExpiry(t *testing.T) {
	s, repo, principal, connection := larkContentFixture(t)
	request := enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: connection.ID}
	use := func(enterpriseconnector.LarkCLIAccess) error { t.Fatal("denied callback ran"); return nil }
	for _, field := range []string{"app", "tenant", "subject"} {
		altered := connection
		switch field {
		case "app":
			altered.AppID = "other-app"
		case "tenant":
			altered.ExternalTenantID = "other-tenant"
		case "subject":
			altered.ExternalSubject = ""
		}
		replaceLarkContentConnection(t, repo, altered)
		if err := s.WithLarkCLICredential(t.Context(), principal, request, use); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
			t.Fatalf("%s provenance error=%v", field, err)
		}
	}
	replaceLarkContentConnection(t, repo, connection)
	expired := s.NowForTest().Add(-time.Minute)
	if err := repo.UpdateCredential(t.Context(), connection.ID, enterpriseconnector.ConnectionCredential{ConnectionID: connection.ID, ExpiresAt: &expired}, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	if err := s.WithLarkCLICredential(t.Context(), principal, request, use); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("expired error=%v", err)
	}
	if err := repo.RevokeConnection(t.Context(), connection.ID, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	if err := s.WithLarkCLICredential(t.Context(), principal, request, use); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("revoked error=%v", err)
	}
}

func TestLarkContentGrantDoesNotSwitchSlackLogin(t *testing.T) {
	repo := enterpriseconnectortest.NewMemoryRepository()
	s, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repo, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	config := enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "app-a", PublicBaseURL: "https://fusion.example", ContentEnabled: true, LarkCLIEnabled: true}
	saved, err := s.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: config, AppSecret: new("secret")})
	if err != nil {
		t.Fatal(err)
	}
	// 本测试只验证身份源与功能开关边界；供应商权限查询由适配器协议测试覆盖。
	s.(*enterpriseconnector.ServiceImpl).StoreRuntimeForTest(enterpriseconnector.DefaultOrganizationID, "lark", enterpriseconnector.TestRuntimeConfig{Provider: &fakeProvider{id: "lark"}, Revision: saved.Revision, ContentEnabled: true})
	member := enterpriseconnector.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, WorkspaceOrganizations: map[string]string{"w1": enterpriseconnector.DefaultOrganizationID}}
	if _, err := s.BeginContentGrant(t.Context(), member, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1"}); err != nil {
		t.Fatalf("content grant before any IM/login provider is configured: %v", err)
	}
	if _, err := repo.GetOrganizationIMPolicy(t.Context(), enterpriseconnector.DefaultOrganizationID); !errors.Is(err, enterpriseconnector.ErrNotFound) {
		t.Fatalf("content authorization created an identity policy: %v", err)
	}
	if _, err := s.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark"}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("unconfigured Lark login unexpectedly active: %v", err)
	}
	if _, err := repo.SaveOrganizationIMPolicy(t.Context(), enterpriseconnector.OrganizationIMPolicy{OrganizationID: enterpriseconnector.DefaultOrganizationID, ActiveProvider: "slack"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginContentGrant(t.Context(), member, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1"}); err != nil {
		t.Fatalf("content grant under Slack login: %v", err)
	}
	if _, err := s.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark"}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("Lark login unexpectedly active: %v", err)
	}
	statuses := s.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID)
	if statuses[0].LoginEnabled || !statuses[0].ContentGrantEnabled || !saved.LarkCLIEnabled {
		t.Fatalf("status=%#v saved=%#v", statuses[0], saved)
	}
	// 旧客户端省略 CLI 开关时保留已保存的功能设置。
	config.LarkCLIEnabled = false
	config.ContentEnabled = false
	saved, err = s.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: config, ExpectedRevision: saved.Revision, LarkCLIUnchanged: true})
	if err != nil || !saved.LarkCLIEnabled || saved.ContentEnabled {
		t.Fatalf("omitted list/disabled content saved=%#v err=%v", saved, err)
	}
	if rows, err := s.ListLarkCLIConnections(t.Context(), member, "w1"); err != nil || len(rows) != 0 {
		t.Fatalf("disabled read tools rows=%#v err=%v", rows, err)
	}
}

func replaceLarkContentConnection(t *testing.T, repo *enterpriseconnectortest.MemoryRepository, connection enterpriseconnector.ContentConnection) {
	t.Helper()
	stored, credential, err := repo.GetConnection(context.Background(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = stored
	if err := repo.SaveConnection(context.Background(), connection, credential); err != nil {
		t.Fatal(err)
	}
}
