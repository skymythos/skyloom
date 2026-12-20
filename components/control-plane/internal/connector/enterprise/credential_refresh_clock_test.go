package enterpriseconnector_test

import (
	"context"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"testing"
	"time"
)

type observedRefreshClaim struct {
	enterpriseconnector.Repository
	completed chan struct{}
}

func (r observedRefreshClaim) TryClaimCredentialRefresh(ctx context.Context, claim enterpriseconnector.CredentialRefreshClaim) (bool, error) {
	claimed, err := r.Repository.TryClaimCredentialRefresh(ctx, claim)
	select {
	case r.completed <- struct{}{}:
	default:
	}
	return claimed, err
}

// 两副本本机时间相差两分钟时，等待者不能将刚签发的 PG 租约判为过期并清除 RT。
func TestPGLarkRefreshLeaseUsesDatabaseClockAcrossServices(t *testing.T) {
	f := newRefreshEntryFixture(t, true)
	f.first.SetNowForTest(func() time.Time { return time.Now().UTC().Add(-61 * time.Second) })
	f.second.SetNowForTest(func() time.Time { return time.Now().UTC().Add(61 * time.Second) })
	f.provider.refreshEntered = make(chan struct{}, 1)
	f.provider.refreshRelease = make(chan struct{})
	claimCompleted := make(chan struct{}, 1)
	f.second.SetRepositoryForTest(observedRefreshClaim{Repository: f.repo, completed: claimCompleted})

	results := make(chan error, 2)
	read := func(s *enterpriseconnector.ServiceImpl) {
		results <- s.WithLarkCLICredential(t.Context(), f.owner, enterpriseconnector.LarkCLIRequest{
			WorkspaceID: "w1", ConnectionID: f.connection.ID,
		}, func(access enterpriseconnector.LarkCLIAccess) error {
			if access.UserAccessToken != "fresh-access" {
				return enterpriseconnector.ErrAuthorization
			}
			return nil
		})
	}
	go read(f.first)
	select {
	case <-f.provider.refreshEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("first service did not enter provider refresh")
	}
	go read(f.second)
	select {
	case <-claimCompleted:
	case <-time.After(5 * time.Second):
		t.Fatal("second service did not inspect the pending lease")
	}
	_, pending, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil || pending.RefreshState != enterpriseconnector.RefreshPending || pending.Token.Ciphertext == "" || f.provider.count() != 1 {
		t.Fatalf("second service cleared an active refresh: %+v err=%v calls=%d", pending, err, f.provider.count())
	}
	close(f.provider.refreshRelease)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("refresh waiter did not complete")
		}
	}
	_, final, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil || final.RefreshState != enterpriseconnector.RefreshIdle || final.Generation != 2 || final.Token.Ciphertext == "" || f.provider.count() != 1 {
		t.Fatalf("refresh did not converge to one stored rotation: %+v err=%v calls=%d", final, err, f.provider.count())
	}
}
