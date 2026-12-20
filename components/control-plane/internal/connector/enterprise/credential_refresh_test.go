package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type renewalProvider struct {
	fakeProvider
	calls   atomic.Int32
	refresh func(context.Context, string) (enterpriseconnector.GrantedCredential, error)
}

func (p *renewalProvider) RefreshContentGrant(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
	p.calls.Add(1)
	return p.refresh(ctx, token)
}

func renewalFixture(t *testing.T) (*enterpriseconnector.ServiceImpl, *enterpriseconnectortest.MemoryRepository, enterpriseconnector.Principal, enterpriseconnector.ContentConnection, *renewalProvider) {
	t.Helper()
	s, repo, principal, connection := larkContentFixture(t)
	now := time.Now().UTC()
	s.SetNowForTest(func() time.Time { return now })
	p := &renewalProvider{fakeProvider: fakeProvider{id: "lark"}}
	p.refresh = func(_ context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
		if token != "refresh-token" {
			t.Errorf("使用了错误 RT: %q", token)
		}
		expiry, refreshExpiry := s.NowForTest().Add(time.Hour), s.NowForTest().Add(24*time.Hour)
		return enterpriseconnector.GrantedCredential{AccessToken: "renewed-user-token", RefreshToken: "rotated-refresh-token", ExpiresAt: &expiry, RefreshTokenExpiresAt: &refreshExpiry}, nil
	}
	s.ClearProvidersForTest()
	s.StoreRuntimeForTest(enterpriseconnector.DefaultOrganizationID, "lark", enterpriseconnector.TestRuntimeConfig{Provider: p, Revision: 1, ContentEnabled: true, AppID: "app-a", ExternalTenantID: "tenant-a"})
	_, credential, err := repo.GetConnection(t.Context(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	expired := now.Add(-time.Second)
	credential.ExpiresAt = &expired
	if err = repo.UpdateCredential(t.Context(), connection.ID, credential, now); err != nil {
		t.Fatal(err)
	}
	return s, repo, principal, connection, p
}

func readRenewal(s *enterpriseconnector.ServiceImpl, ctx context.Context, principal enterpriseconnector.Principal, id string, called *atomic.Int32) error {
	return s.WithLarkCLICredential(ctx, principal, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: id}, func(access enterpriseconnector.LarkCLIAccess) error {
		called.Add(1)
		if access.UserAccessToken != "renewed-user-token" {
			return errors.New("没有使用已落库的新 UAT")
		}
		return nil
	})
}

// 已过期但可续期的本人授权仍在目录中就绪；续期不制造新连接或失效 Task Grant。
func TestLarkCredentialRenewsOnDemandAndRetainsAuthority(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	before, old, _ := repo.GetConnection(t.Context(), connection.ID)
	rows, err := s.ListLarkCLIConnections(t.Context(), principal, "w1")
	if err != nil || len(rows) != 1 || !rows[0].Ready {
		t.Fatalf("自动续期连接未被发现: %+v %v", rows, err)
	}
	var called atomic.Int32
	if err = readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil {
		t.Fatal(err)
	}
	if err = readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil {
		t.Fatal(err)
	}
	after, current, _ := repo.GetConnection(t.Context(), connection.ID)
	grant, err := s.DecodeConnectionGrantForTest(t.Context(), after, current)
	if err != nil || provider.calls.Load() != 1 || called.Load() != 2 || grant.RefreshToken != "rotated-refresh-token" || current.RefreshTokenExpiresAt == nil {
		t.Fatalf("轮换结果错误: calls=%d used=%d err=%v", provider.calls.Load(), called.Load(), err)
	}
	if after.Revision != before.Revision || current.Generation != old.Generation+1 || !slices.Equal(after.GrantedScopes, before.GrantedScopes) {
		t.Fatalf("轮换错误地改变授权: before=%+v after=%+v", before, after)
	}
}

func TestLarkCredentialTemporaryFailureBacksOffAndRecovers(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	good := provider.refresh
	provider.refresh = func(context.Context, string) (enterpriseconnector.GrantedCredential, error) {
		return enterpriseconnector.GrantedCredential{}, enterpriseconnector.NewLarkRefreshFailureForTest(0, true)
	}
	var called atomic.Int32
	for range 2 {
		if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
			t.Fatalf("临时错误=%v", err)
		}
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if provider.calls.Load() != 1 || called.Load() != 0 || credential.RefreshState != enterpriseconnector.RefreshRetry || credential.Token.Ciphertext == "" {
		t.Fatal("临时故障未保留凭据/退避，或泄露旧内容")
	}
	next := s.NowForTest().Add(enterpriseconnector.CredentialRefreshBackoff + time.Second)
	s.SetNowForTest(func() time.Time { return next })
	provider.refresh = good
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || provider.calls.Load() != 2 {
		t.Fatalf("退避后未恢复: %v calls=%d", err, provider.calls.Load())
	}
}

// invalid RT 与写后结果未知都不能重放；保留 revoked 和需重授权这两种业务事实的区别。
func TestLarkCredentialPermanentOrUnknownFailureDoesNotReplay(t *testing.T) {
	for _, failure := range []error{enterpriseconnector.ErrAuthorization, enterpriseconnector.NewLarkRefreshFailureForTest(0, false)} {
		t.Run(failure.Error(), func(t *testing.T) {
			s, repo, principal, connection, provider := renewalFixture(t)
			provider.refresh = func(context.Context, string) (enterpriseconnector.GrantedCredential, error) {
				return enterpriseconnector.GrantedCredential{}, failure
			}
			var called atomic.Int32
			for range 2 {
				if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
					t.Fatalf("永久/未知故障=%v", err)
				}
			}
			current, credential, _ := repo.GetConnection(t.Context(), connection.ID)
			if provider.calls.Load() != 1 || called.Load() != 0 || credential.Token.Ciphertext != "" || credential.RefreshState != enterpriseconnector.RefreshReauthorize || current.Status != enterpriseconnector.ConnectionActive {
				t.Fatal("未知刷新被重放或冒充了用户撤权")
			}
			rows, err := s.ListLarkCLIConnections(t.Context(), principal, "w1")
			if err != nil || len(rows) != 1 || rows[0].Ready {
				t.Fatalf("失效授权仍显示就绪: %+v %v", rows, err)
			}
		})
	}
}

func TestLarkCredentialRejectsExpiredRefreshTokenWithoutNetwork(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	past := s.NowForTest().Add(-time.Second)
	credential.RefreshTokenExpiresAt = &past
	if err := repo.UpdateCredential(t.Context(), connection.ID, credential, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) || provider.calls.Load() != 0 || called.Load() != 0 {
		t.Fatalf("过期 RT 仍发送: %v", err)
	}
}

func TestLarkCredentialRefreshCanOnlyNarrowScopes(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	good := provider.refresh
	provider.refresh = func(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
		grant, err := good(ctx, token)
		grant.Scopes = []string{"offline_access", "unrequested:write"}
		return grant, err
	}
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrConnectionRevoked) || called.Load() != 0 {
		t.Fatalf("旧授权快照仍执行: %v", err)
	}
	current, _, _ := repo.GetConnection(t.Context(), connection.ID)
	if current.Revision != connection.Revision+1 || !slices.Equal(current.GrantedScopes, []string{"offline_access"}) {
		t.Fatalf("刷新扩权或未推进授权代次: %+v", current)
	}
	// 新的 CLI 请求使用更新后的权限事实；具体 API 是否允许由供应商决定。
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || called.Load() != 1 {
		t.Fatalf("缩权后 CLI 被本地权限列表阻断: %v", err)
	}
}

func TestLarkCredentialMissingRefreshTokenIsNotReadyOrSent(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	wrapped, err := s.WrapForTest(t.Context(), []byte("old-access\n"), []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		t.Fatal(err)
	}
	credential.Token = wrapped
	if err = repo.UpdateCredential(t.Context(), connection.ID, credential, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListLarkCLIConnections(t.Context(), principal, "w1")
	if err != nil || len(rows) != 1 || rows[0].Ready {
		t.Fatalf("无 RT 仍承诺可用: %+v %v", rows, err)
	}
	var called atomic.Int32
	if err = readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) || provider.calls.Load() != 0 {
		t.Fatalf("无 RT 仍请求刷新: %v", err)
	}
}
