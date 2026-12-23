package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"sync/atomic"
	"testing"
	"time"
)

type ambiguousRefreshClaim struct{ enterpriseconnector.Repository }

func (r ambiguousRefreshClaim) TryClaimCredentialRefresh(ctx context.Context, claim enterpriseconnector.CredentialRefreshClaim) (bool, error) {
	acquired, err := r.Repository.TryClaimCredentialRefresh(ctx, claim)
	if err == nil && acquired {
		return false, errors.New("injected lost claim acknowledgement")
	}
	return acquired, err
}

func TestLarkCredentialLostClaimAcknowledgementPreservesUnsentToken(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	s.SetRepositoryForTest(ambiguousRefreshClaim{Repository: repo})
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("claim 确认丢失=%v", err)
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if provider.calls.Load() != 0 || credential.RefreshState != enterpriseconnector.RefreshRetry || credential.Token.Ciphertext == "" {
		t.Fatal("未发送的 RT 因 claim 确认丢失而作废")
	}
	s.SetRepositoryForTest(repo)
	next := s.NowForTest().Add(enterpriseconnector.CredentialRefreshBackoff + time.Second)
	s.SetNowForTest(func() time.Time { return next })
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || provider.calls.Load() != 1 {
		t.Fatalf("恢复 claim 后不能续期: %v calls=%d", err, provider.calls.Load())
	}
}

func TestLarkConnectionViewUsesGrantStateInsteadOfAccessExpiry(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	rows, err := s.ListConnections(t.Context(), principal, "w1")
	if err != nil || len(rows) != 1 || rows[0].Status != enterpriseconnector.ConnectionActive {
		t.Fatalf("可续期连接被要求重新授权: %+v %v", rows, err)
	}
	provider.refresh = func(context.Context, string) (enterpriseconnector.GrantedCredential, error) {
		return enterpriseconnector.GrantedCredential{}, enterpriseconnector.ErrAuthorization
	}
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("失效 RT=%v", err)
	}
	rows, err = s.ListConnections(t.Context(), principal, "w1")
	if err != nil || len(rows) != 1 || rows[0].Status != enterpriseconnector.ConnectionExpired {
		t.Fatalf("需重授权状态未投影: %+v %v", rows, err)
	}
	stored, _, _ := repo.GetConnection(t.Context(), connection.ID)
	if stored.Status != enterpriseconnector.ConnectionActive || stored.Revision != connection.Revision {
		t.Fatal("只读目录改变了持久授权或冒充用户撤权")
	}
}

type boundedRenewalCipher struct {
	testCipher
	budget time.Duration
	calls  atomic.Int32
}

func (c *boundedRenewalCipher) Unwrap(ctx context.Context, version, ciphertext string, aad []byte) ([]byte, error) {
	deadline, ok := ctx.Deadline()
	if c.calls.Add(1) == 1 && (!ok || time.Until(deadline) > c.budget+time.Second) {
		return nil, errors.New("refresh preflight has no bounded context")
	}
	return c.testCipher.Unwrap(ctx, version, ciphertext, aad)
}

func TestLarkCredentialPreflightIsBoundedBeforeHTTP(t *testing.T) {
	s, _, principal, connection, provider := renewalFixture(t)
	s.SetCipherForTest(&boundedRenewalCipher{budget: enterpriseconnector.CredentialRefreshBudget})
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || provider.calls.Load() != 1 {
		t.Fatalf("刷新前置无界或续期失败: %v", err)
	}
}
