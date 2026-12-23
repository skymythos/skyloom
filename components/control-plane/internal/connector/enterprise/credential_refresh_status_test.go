package enterpriseconnector_test

import (
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"testing"
	"time"
)

// 状态投影和租约使用相同 PG 时间；本机快两分钟不能把活跃刷新显示为失效。
func TestPGLarkConnectionViewUsesDatabaseLeaseDeadline(t *testing.T) {
	f := newRefreshEntryFixture(t, true)
	f.first.SetNowForTest(func() time.Time { return time.Now().UTC().Add(2 * time.Minute) })
	connection, credential, err := f.repo.GetConnection(t.Context(), f.connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claim := enterpriseconnector.CredentialRefreshClaim{ConnectionID: connection.ID, ConnectionRevision: connection.Revision, Generation: credential.Generation, LeaseID: "view-lease", Now: now, Deadline: now.Add(enterpriseconnector.CredentialRefreshLease)}
	if acquired, err := f.repo.TryClaimCredentialRefresh(t.Context(), claim); err != nil || !acquired {
		t.Fatalf("claim=%v err=%v", acquired, err)
	}
	rows, err := f.first.ListConnections(t.Context(), f.owner, "w1")
	if err != nil || len(rows) != 1 || rows[0].Status != enterpriseconnector.ConnectionActive {
		t.Fatalf("本机时间提前使刷新失效: %+v %v", rows, err)
	}
	_, err = enterpriseconnector.PoolForTest(f.repo).Exec(t.Context(), `UPDATE enterprise_connector.connection_credentials SET refresh_deadline=clock_timestamp()-interval '1 second' WHERE connection_id=$1`, connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	rows, err = f.first.ListConnections(t.Context(), f.owner, "w1")
	if err != nil || len(rows) != 1 || rows[0].Status != enterpriseconnector.ConnectionExpired {
		t.Fatalf("超时 pending 仍显示可用: %+v %v", rows, err)
	}
	directory, err := f.first.ListLarkCLIConnections(t.Context(), f.owner, "w1")
	if err != nil || len(directory) != 1 || directory[0].Ready {
		t.Fatalf("状态投影与工具目录不一致: %+v %v", directory, err)
	}
	_, stored, _ := f.repo.GetConnection(t.Context(), connection.ID)
	if stored.RefreshState != enterpriseconnector.RefreshPending || stored.Token.Ciphertext == "" {
		t.Fatal("目录读取改变了持久凭据")
	}
	err = f.first.WithLarkCLICredential(t.Context(), f.owner, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: connection.ID}, func(enterpriseconnector.LarkCLIAccess) error {
		t.Fatal("超时刷新交付了 token")
		return nil
	})
	if !errors.Is(err, enterpriseconnector.ErrAuthorization) || f.provider.count() != 0 {
		t.Fatalf("超时 pending 重放 RT: %v calls=%d", err, f.provider.count())
	}
}
