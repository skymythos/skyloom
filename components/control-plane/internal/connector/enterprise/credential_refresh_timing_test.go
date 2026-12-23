package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"sync/atomic"
	"testing"
	"time"
)

func awaitRenewal(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("等待刷新超时")
	}
}

func blockedRenewal(provider *renewalProvider) (<-chan struct{}, chan<- struct{}) {
	entered, release := make(chan struct{}), make(chan struct{})
	good := provider.refresh
	provider.refresh = func(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
		close(entered)
		select {
		case <-release:
			return good(ctx, token)
		case <-ctx.Done():
			return enterpriseconnector.GrantedCredential{}, ctx.Err()
		}
	}
	return entered, release
}

func TestLarkCredentialCanceledWaiterDoesNotCancelOwner(t *testing.T) {
	s, _, principal, connection, provider := renewalFixture(t)
	entered, release := blockedRenewal(provider)
	var called atomic.Int32
	ownerResult := make(chan error, 1)
	go func() { ownerResult <- readRenewal(s, t.Context(), principal, connection.ID, &called) }()
	awaitRenewal(t, entered)
	waitCtx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if err := readRenewal(s, waitCtx, principal, connection.ID, &called); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待者未响应取消: %v", err)
	}
	close(release)
	if err := <-ownerResult; err != nil {
		t.Fatal(err)
	}
	if provider.calls.Load() != 1 || called.Load() != 1 {
		t.Fatalf("等待者取消影响刷新: calls=%d used=%d", provider.calls.Load(), called.Load())
	}
}

func TestLarkCredentialRevokedDuringRefreshCannotWriteBack(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	entered, release := blockedRenewal(provider)
	var called atomic.Int32
	result := make(chan error, 1)
	go func() { result <- readRenewal(s, t.Context(), principal, connection.ID, &called) }()
	awaitRenewal(t, entered)
	if err := repo.RevokeConnection(t.Context(), connection.ID, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; err == nil {
		t.Fatal("撤权后仍返回成功")
	}
	current, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if called.Load() != 0 || credential.Token.Ciphertext != "" || current.Status != enterpriseconnector.ConnectionRevoked {
		t.Fatal("晚到的新 token 复活了已撤权连接")
	}
}

func TestLarkCredentialConfigChangedDuringRefreshDiscardsTokens(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	entered, release := blockedRenewal(provider)
	var called atomic.Int32
	result := make(chan error, 1)
	go func() { result <- readRenewal(s, t.Context(), principal, connection.ID, &called) }()
	awaitRenewal(t, entered)
	record, _ := repo.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "lark")
	if _, err := repo.SaveProviderConfig(t.Context(), record, nil, record.Config.Revision); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("配置变化后=%v", err)
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if called.Load() != 0 || credential.Token.Ciphertext != "" || credential.RefreshState != enterpriseconnector.RefreshReauthorize {
		t.Fatal("更换配置后仍交付旧配置续出的 token")
	}
}

// 服务端已返回新 token 后，请求取消不能让已消耗 RT 的新代次丢失。
func TestLarkCredentialPersistsSuccessfulRotationAfterCancellation(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	good := provider.refresh
	provider.refresh = func(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
		grant, err := good(ctx, token)
		cancel()
		return grant, err
	}
	var called atomic.Int32
	if err := readRenewal(s, ctx, principal, connection.ID, &called); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消请求=%v", err)
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if credential.RefreshState != enterpriseconnector.RefreshIdle || called.Load() != 0 {
		t.Fatal("取消后新凭据未完成落库或仍执行回调")
	}
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || provider.calls.Load() != 1 {
		t.Fatalf("下次请求未复用新代次: %v calls=%d", err, provider.calls.Load())
	}
}

type lostRefreshWrite struct{ enterpriseconnector.Repository }

func (r lostRefreshWrite) FinishCredentialRefresh(context.Context, enterpriseconnector.CredentialRefreshClaim, enterpriseconnector.CredentialRefreshResult, time.Time) error {
	return errors.New("injected database write failure")
}

func TestLarkCredentialFailedPersistenceNeverReplaysRefreshToken(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	s.SetRepositoryForTest(lostRefreshWrite{Repository: repo})
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err == nil {
		t.Fatal("没有落库的新 token 被使用")
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if credential.RefreshState != enterpriseconnector.RefreshPending || called.Load() != 0 {
		t.Fatal("不确定落库未保留 pending 围栏")
	}
	s.SetRepositoryForTest(repo)
	next := s.NowForTest().Add(enterpriseconnector.CredentialRefreshLease + time.Second)
	s.SetNowForTest(func() time.Time { return next })
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("过期 pending 未要求重授权: %v", err)
	}
	_, credential, _ = repo.GetConnection(t.Context(), connection.ID)
	if provider.calls.Load() != 1 || credential.Token.Ciphertext != "" {
		t.Fatal("可能已消耗的 RT 被再次发送")
	}
}

type unavailableRenewalCipher struct{ testCipher }

func (unavailableRenewalCipher) Unwrap(context.Context, string, string, []byte) ([]byte, error) {
	return nil, enterpriseconnector.ErrSecretUnavailable
}

func TestLarkCredentialCipherOutagePreservesUnsentRefreshToken(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	s.SetCipherForTest(unavailableRenewalCipher{})
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("密钥服务故障=%v", err)
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if provider.calls.Load() != 0 || credential.RefreshState != enterpriseconnector.RefreshRetry || credential.Token.Ciphertext == "" {
		t.Fatal("未发送的 RT 因临时密钥故障丢失")
	}
	s.SetCipherForTest(testCipher{})
	next := s.NowForTest().Add(enterpriseconnector.CredentialRefreshBackoff + time.Second)
	s.SetNowForTest(func() time.Time { return next })
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil {
		t.Fatal(err)
	}
}

func TestLarkCredentialRejectsInvalidRotationBeforeUse(t *testing.T) {
	cases := map[string]func(*enterpriseconnector.GrantedCredential){
		"missing access":  func(g *enterpriseconnector.GrantedCredential) { g.AccessToken = "" },
		"missing refresh": func(g *enterpriseconnector.GrantedCredential) { g.RefreshToken = "" },
		"same refresh":    func(g *enterpriseconnector.GrantedCredential) { g.RefreshToken = "refresh-token" },
		"missing expiry":  func(g *enterpriseconnector.GrantedCredential) { g.ExpiresAt = nil },
		"other tenant":    func(g *enterpriseconnector.GrantedCredential) { g.TenantID = "other" },
		"other subject":   func(g *enterpriseconnector.GrantedCredential) { g.Subject = "other" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, repo, principal, connection, provider := renewalFixture(t)
			good := provider.refresh
			provider.refresh = func(ctx context.Context, token string) (enterpriseconnector.GrantedCredential, error) {
				grant, err := good(ctx, token)
				mutate(&grant)
				return grant, err
			}
			var called atomic.Int32
			if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
				t.Fatalf("错误轮换响应=%v", err)
			}
			_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
			if called.Load() != 0 || credential.RefreshState != enterpriseconnector.RefreshReauthorize {
				t.Fatal("非法响应被交给工具")
			}
		})
	}
}
