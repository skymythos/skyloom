package enterpriseconnector_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type refreshRepository interface {
	SaveConnection(context.Context, enterpriseconnector.ContentConnection, enterpriseconnector.ConnectionCredential) error
	GetConnection(context.Context, string) (enterpriseconnector.ContentConnection, enterpriseconnector.ConnectionCredential, error)
	TryClaimCredentialRefresh(context.Context, enterpriseconnector.CredentialRefreshClaim) (bool, error)
	FinishCredentialRefresh(context.Context, enterpriseconnector.CredentialRefreshClaim, enterpriseconnector.CredentialRefreshResult, time.Time) error
	UpdateCredential(context.Context, string, enterpriseconnector.ConnectionCredential, time.Time) error
	RevokeConnection(context.Context, string, time.Time) error
}

func TestMemoryCredentialRefresh(t *testing.T) {
	verifyCredentialRefreshRepository(t, enterpriseconnectortest.NewMemoryRepository())
}

func TestPostgresCredentialRefresh(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	verifyCredentialRefreshRepository(t, repository)
}

func verifyCredentialRefreshRepository(t *testing.T, repository refreshRepository) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	connectionID := "refresh-" + now.Format("20060102150405.000000")
	expires := now.Add(time.Minute)
	refreshExpires := now.Add(24 * time.Hour)
	connection := enterpriseconnector.ContentConnection{
		ID: connectionID, Provider: "lark", WorkspaceID: "workspace", OwnerUserID: "owner", Status: enterpriseconnector.ConnectionActive,
		GrantedScopes: []string{"docs:read", "sheets:read"}, ExpiresAt: &expires, CreatedAt: now, UpdatedAt: now,
	}
	credential := enterpriseconnector.ConnectionCredential{ConnectionID: connectionID, Token: enterpriseconnector.TokenEnvelope{Ciphertext: "old", KeyVersion: "v1"}, ExpiresAt: &expires, RefreshTokenExpiresAt: &refreshExpires}
	wrongConnection := credential
	wrongConnection.ConnectionID = connectionID + "-wrong"
	if err := repository.SaveConnection(ctx, connection, wrongConnection); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("mismatched credential connection=%v", err)
	}
	if err := repository.SaveConnection(ctx, connection, credential); err != nil {
		t.Fatal(err)
	}
	storedConnection, storedCredential, err := repository.GetConnection(ctx, connectionID)
	if err != nil || storedConnection.Revision != 1 || storedCredential.Generation != 1 || storedCredential.RefreshTokenExpiresAt == nil {
		t.Fatalf("initial connection=%+v credential=%+v err=%v", storedConnection, storedCredential, err)
	}
	claim := enterpriseconnector.CredentialRefreshClaim{ConnectionID: connectionID, ConnectionRevision: 1, Generation: 1, LeaseID: "lease-1", Now: now, Deadline: now.Add(time.Minute)}
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, claim); err != nil || !claimed {
		t.Fatalf("first claim=%v err=%v", claimed, err)
	}
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, claim); err != nil || claimed {
		t.Fatalf("duplicate claim=%v err=%v", claimed, err)
	}
	if err := repository.UpdateCredential(ctx, connectionID, credential, now); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("legacy update during refresh=%v", err)
	}
	rotatedExpiry := now.Add(2 * time.Hour)
	rotatedRTExpiry := now.Add(48 * time.Hour)
	result := enterpriseconnector.CredentialRefreshResult{Phase: enterpriseconnector.RefreshIdle, Credential: enterpriseconnector.ConnectionCredential{Token: enterpriseconnector.TokenEnvelope{Ciphertext: "rotated", KeyVersion: "v2"}, ExpiresAt: &rotatedExpiry, RefreshTokenExpiresAt: &rotatedRTExpiry}, Scopes: []string{"docs:read"}}
	if err := repository.FinishCredentialRefresh(ctx, claim, result, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	storedConnection, storedCredential, err = repository.GetConnection(ctx, connectionID)
	if err != nil || storedConnection.Revision != 2 || storedCredential.Generation != 2 || storedCredential.Token.Ciphertext != "rotated" || storedCredential.RefreshTokenExpiresAt == nil || !storedCredential.RefreshTokenExpiresAt.Equal(rotatedRTExpiry) {
		t.Fatalf("rotated connection=%+v credential=%+v err=%v", storedConnection, storedCredential, err)
	}
	if err := repository.FinishCredentialRefresh(ctx, claim, result, now.Add(2*time.Second)); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("duplicate completion=%v", err)
	}
	claim2 := enterpriseconnector.CredentialRefreshClaim{ConnectionID: connectionID, ConnectionRevision: 2, Generation: 2, LeaseID: "lease-2", Now: now.Add(2 * time.Second), Deadline: now.Add(time.Minute)}
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, claim2); err != nil || !claimed {
		t.Fatalf("second claim=%v err=%v", claimed, err)
	}
	retryAt := now.Add(10 * time.Minute)
	if err := repository.FinishCredentialRefresh(ctx, claim2, enterpriseconnector.CredentialRefreshResult{Phase: enterpriseconnector.RefreshRetry, RetryAt: &retryAt}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	storedConnection, storedCredential, err = repository.GetConnection(ctx, connectionID)
	if err != nil || storedCredential.Token.Ciphertext != "rotated" || storedCredential.Generation != 3 || storedCredential.RefreshState != enterpriseconnector.RefreshRetry || storedConnection.Revision != 2 {
		t.Fatalf("retry connection=%+v credential=%+v err=%v", storedConnection, storedCredential, err)
	}
	claim3 := enterpriseconnector.CredentialRefreshClaim{ConnectionID: connectionID, ConnectionRevision: 2, Generation: 3, LeaseID: "lease-3", Now: now.Add(9 * time.Minute), Deadline: now.Add(11 * time.Minute)}
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, claim3); err != nil || claimed {
		t.Fatalf("early retry claim=%v err=%v", claimed, err)
	}
	// Memory 按可注入的调用时间推进；PG 使用数据库时钟，直接把持久退避改为已到期。
	setPostgresRefreshTime(t, repository, connectionID, "refresh_retry_at")
	claim3.Now = retryAt
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, claim3); err != nil || !claimed {
		t.Fatalf("due retry claim=%v err=%v", claimed, err)
	}
	setPostgresRefreshTime(t, repository, connectionID, "refresh_deadline")
	if claimed, err := repository.TryClaimCredentialRefresh(ctx, enterpriseconnector.CredentialRefreshClaim{ConnectionID: connectionID, ConnectionRevision: 2, Generation: 3, LeaseID: "other", Now: claim3.Deadline, Deadline: claim3.Deadline.Add(time.Minute)}); err != nil || claimed {
		t.Fatalf("expired lease claim=%v err=%v", claimed, err)
	}
	storedConnection, storedCredential, err = repository.GetConnection(ctx, connectionID)
	if err != nil || storedCredential.RefreshState != enterpriseconnector.RefreshReauthorize || storedCredential.Token.Ciphertext != "" || storedCredential.RefreshTokenExpiresAt != nil || storedCredential.Generation != 4 || storedConnection.ExpiresAt != nil {
		t.Fatalf("expired lease connection=%+v credential=%+v err=%v", storedConnection, storedCredential, err)
	}
	if err := repository.FinishCredentialRefresh(ctx, claim3, result, claim3.Deadline.Add(time.Second)); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("late completion=%v", err)
	}
	if err := repository.RevokeConnection(ctx, connectionID, claim3.Deadline.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	storedConnection, _, err = repository.GetConnection(ctx, connectionID)
	if err != nil || storedConnection.Status != enterpriseconnector.ConnectionRevoked || storedConnection.Revision != 3 {
		t.Fatalf("revoked connection=%+v err=%v", storedConnection, err)
	}

	// 两个工作进程只能有一个取得相同代次的刷新权；撤权后胜者也不能写回。
	connection.ID = connectionID + "-race"
	connection.Revision = 1
	credential.ConnectionID = connection.ID
	if err := repository.SaveConnection(ctx, connection, credential); err != nil {
		t.Fatal(err)
	}
	claims := []enterpriseconnector.CredentialRefreshClaim{
		{ConnectionID: connection.ID, ConnectionRevision: 1, Generation: 1, LeaseID: "race-1", Now: now, Deadline: now.Add(time.Minute)},
		{ConnectionID: connection.ID, ConnectionRevision: 1, Generation: 1, LeaseID: "race-2", Now: now, Deadline: now.Add(time.Minute)},
	}
	type claimOutcome struct {
		index   int
		claimed bool
		err     error
	}
	outcomes := make(chan claimOutcome, len(claims))
	var workers sync.WaitGroup
	for i := range claims {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			claimed, err := repository.TryClaimCredentialRefresh(ctx, claims[index])
			outcomes <- claimOutcome{index: index, claimed: claimed, err: err}
		}(i)
	}
	workers.Wait()
	close(outcomes)
	winner := -1
	for outcome := range outcomes {
		if outcome.err != nil {
			t.Fatal(outcome.err)
		}
		if outcome.claimed {
			if winner >= 0 {
				t.Fatal("two workers claimed one credential generation")
			}
			winner = outcome.index
		}
	}
	if winner < 0 {
		t.Fatal("no worker claimed credential generation")
	}
	if err := repository.RevokeConnection(ctx, connection.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := repository.FinishCredentialRefresh(ctx, claims[winner], result, now.Add(2*time.Second)); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("completion after revoke=%v", err)
	}
	storedConnection, storedCredential, err = repository.GetConnection(ctx, connection.ID)
	if err != nil || storedConnection.Status != enterpriseconnector.ConnectionRevoked || storedCredential.Token.Ciphertext != "" {
		t.Fatalf("revoked race connection=%+v credential=%+v err=%v", storedConnection, storedCredential, err)
	}
}

// setPostgresRefreshTime 仅用于让 PG 集成用例跨越分钟级状态，不依赖进程墙钟或 sleep。
func setPostgresRefreshTime(t *testing.T, repository refreshRepository, id, column string) {
	t.Helper()
	pg, ok := repository.(*enterpriseconnector.PostgresRepository)
	if !ok {
		return
	}
	if column != "refresh_retry_at" && column != "refresh_deadline" {
		t.Fatalf("invalid refresh time column %q", column)
	}
	_, err := enterpriseconnector.PoolForTest(pg).Exec(t.Context(), `UPDATE enterprise_connector.connection_credentials SET `+column+`=clock_timestamp()-interval '1 second' WHERE connection_id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
}
