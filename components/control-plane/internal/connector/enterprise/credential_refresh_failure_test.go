package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"sync/atomic"
	"testing"
	"time"
)

type ambiguousRefreshWrite struct{ enterpriseconnector.Repository }

func (r ambiguousRefreshWrite) FinishCredentialRefresh(ctx context.Context, claim enterpriseconnector.CredentialRefreshClaim, result enterpriseconnector.CredentialRefreshResult, now time.Time) error {
	if err := r.Repository.FinishCredentialRefresh(ctx, claim, result, now); err != nil {
		return err
	}
	return errors.New("injected lost commit acknowledgement")
}

func TestLarkCredentialLostCommitAcknowledgementUsesSavedGeneration(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	s.SetRepositoryForTest(ambiguousRefreshWrite{Repository: repo})
	var called atomic.Int32
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err == nil || called.Load() != 0 {
		t.Fatal("提交确认丢失却仍交付内容")
	}
	s.SetRepositoryForTest(repo)
	if err := readRenewal(s, t.Context(), principal, connection.ID, &called); err != nil || provider.calls.Load() != 1 {
		t.Fatalf("已提交结果被重刷: err=%v calls=%d", err, provider.calls.Load())
	}
}

type unavailableRenewalWrap struct{ testCipher }

func (unavailableRenewalWrap) Wrap(context.Context, []byte, []byte) (string, error) {
	return "", enterpriseconnector.ErrSecretUnavailable
}

func TestLarkCredentialCannotEncryptConsumedRotationRequiresAuthorization(t *testing.T) {
	s, repo, principal, connection, provider := renewalFixture(t)
	s.SetCipherForTest(unavailableRenewalWrap{})
	var called atomic.Int32
	for range 2 {
		if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
			t.Fatalf("已消耗 RT 加密失败=%v", err)
		}
	}
	_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
	if provider.calls.Load() != 1 || called.Load() != 0 || credential.Token.Ciphertext != "" || credential.RefreshState != enterpriseconnector.RefreshReauthorize {
		t.Fatal("加密失败后仍重放旧 RT 或使用未保存的新 UAT")
	}
}

func TestLarkCredentialUnavailableRuntimeDoesNotConsumeRefreshToken(t *testing.T) {
	for _, unavailable := range []string{"missing", "stale"} {
		t.Run(unavailable, func(t *testing.T) {
			s, repo, principal, connection, provider := renewalFixture(t)
			if unavailable == "missing" {
				s.ClearProvidersForTest()
			} else {
				s.BumpProviderRevisionForTest()
			}
			var called atomic.Int32
			if err := readRenewal(s, t.Context(), principal, connection.ID, &called); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
				t.Fatalf("运行时不可用=%v", err)
			}
			_, credential, _ := repo.GetConnection(t.Context(), connection.ID)
			if provider.calls.Load() != 0 || credential.RefreshState != enterpriseconnector.RefreshRetry || credential.Token.Ciphertext == "" {
				t.Fatal("运行时故障错误地消费了 RT")
			}
		})
	}
}
