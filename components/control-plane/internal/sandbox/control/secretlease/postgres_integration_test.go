package secretlease

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresBrokerPersistsEncryptedMaterialAndFencesOneTimeExchange(t *testing.T) {
	pool := openTestPool(t)
	keys, err := llmgateway.NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	first, err := NewPostgresBroker(pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = first.Migrate(t.Context()); err != nil {
		t.Fatalf("idempotent Migrate() = %v", err)
	}
	var retiredTransactionsDropped bool
	if err = pool.QueryRow(t.Context(), `SELECT to_regclass('external_secret_lease_transactions') IS NULL`).Scan(&retiredTransactionsDropped); err != nil || !retiredTransactionsDropped {
		t.Fatalf("retired external_secret_lease_transactions dropped=%v error=%v", retiredTransactionsDropped, err)
	}
	second, err := NewPostgresBroker(pool, keys)
	if err != nil {
		t.Fatal(err)
	}

	lease, err := first.Issue(t.Context(), "runner:sandbox-1", time.Minute, true, sandbox.SecretMaterial{"TOKEN": []byte("postgres-plaintext-probe")})
	if err != nil {
		t.Fatal(err)
	}
	var ciphertext string
	if err = pool.QueryRow(t.Context(), `SELECT material_ciphertext FROM secret_leases WHERE lease_id=$1`, lease.LeaseID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ciphertext, "postgres-plaintext-probe") {
		t.Fatal("PostgreSQL material ciphertext contains plaintext")
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, broker := range []*PostgresBroker{first, second} {
		wait.Add(1)
		go func(value *PostgresBroker) {
			defer wait.Done()
			<-start
			material, exchangeErr := value.Exchange(context.Background(), lease, lease.Audience)
			if exchangeErr == nil && string(material["TOKEN"]) != "postgres-plaintext-probe" {
				exchangeErr = errors.New("exchange returned wrong material")
			}
			results <- exchangeErr
		}(broker)
	}
	close(start)
	wait.Wait()
	close(results)
	succeeded, consumed := 0, 0
	for result := range results {
		switch {
		case result == nil:
			succeeded++
		case errors.Is(result, sandbox.ErrSecretLeaseConsumed):
			consumed++
		default:
			t.Fatalf("concurrent Exchange() error = %v", result)
		}
	}
	if succeeded != 1 || consumed != 1 {
		t.Fatalf("concurrent Exchange() outcomes: succeeded=%d consumed=%d", succeeded, consumed)
	}
	var ciphertextCleared bool
	if err = pool.QueryRow(t.Context(), `SELECT material_ciphertext IS NULL FROM secret_leases WHERE lease_id=$1`, lease.LeaseID).Scan(&ciphertextCleared); err != nil || !ciphertextCleared {
		t.Fatalf("consumed ciphertext cleared=%v error=%v", ciphertextCleared, err)
	}

	reusable, err := first.Issue(t.Context(), "mcp:github", time.Minute, false, sandbox.SecretMaterial{"TOKEN": []byte("reusable")})
	if err != nil {
		t.Fatal(err)
	}
	for _, broker := range []*PostgresBroker{first, second} {
		material, exchangeErr := broker.Exchange(t.Context(), reusable, reusable.Audience)
		if exchangeErr != nil || string(material["TOKEN"]) != "reusable" {
			t.Fatalf("reusable Exchange() = %#v, %v", material, exchangeErr)
		}
	}
	if err = second.Revoke(t.Context(), reusable.LeaseID); err != nil {
		t.Fatal(err)
	}
	if _, err = first.Exchange(t.Context(), reusable, reusable.Audience); !errors.Is(err, sandbox.ErrSecretLeaseRevoked) {
		t.Fatalf("Exchange(revoked after restart) = %v", err)
	}
}

func TestPostgresBrokerBatchReservationSurvivesReplicaChangeAndIsAtomic(t *testing.T) {
	pool := openTestPool(t)
	keys, err := llmgateway.NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	first, _ := NewPostgresBroker(pool, keys)
	if err = first.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	second, _ := NewPostgresBroker(pool, keys)

	firstLease, _ := first.Issue(t.Context(), "runner:sandbox", time.Minute, true, sandbox.SecretMaterial{"A": []byte("a")})
	secondLease, _ := first.Issue(t.Context(), "git:sandbox", time.Minute, true, sandbox.SecretMaterial{"B": []byte("b")})
	prepared, err := first.PrepareBatch(t.Context(), []sandbox.SecretLeaseRef{firstLease, secondLease})
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.Materials) != 2 || string(prepared.Materials[0]["A"]) != "a" || string(prepared.Materials[1]["B"]) != "b" {
		t.Fatalf("PrepareBatch() materials = %#v", prepared.Materials)
	}
	if _, err = second.Exchange(t.Context(), firstLease, firstLease.Audience); !errors.Is(err, sandbox.ErrSecretLeaseConsumed) {
		t.Fatalf("reserved lease Exchange() = %v", err)
	}
	if err = second.CommitBatch(t.Context(), prepared.ID); err != nil {
		t.Fatal(err)
	}
	if err = first.CommitBatch(t.Context(), prepared.ID); err != nil {
		t.Fatalf("idempotent CommitBatch() = %v", err)
	}
	for _, lease := range []sandbox.SecretLeaseRef{firstLease, secondLease} {
		if _, exchangeErr := first.Exchange(t.Context(), lease, lease.Audience); !errors.Is(exchangeErr, sandbox.ErrSecretLeaseConsumed) {
			t.Fatalf("Exchange(committed %s) = %v", lease.LeaseID, exchangeErr)
		}
	}

	abortedLease, _ := first.Issue(t.Context(), "runner:abort", time.Minute, true, sandbox.SecretMaterial{"TOKEN": []byte("abort")})
	aborted, err := first.PrepareBatch(t.Context(), []sandbox.SecretLeaseRef{abortedLease})
	if err != nil {
		t.Fatal(err)
	}
	if err = second.AbortBatch(t.Context(), aborted.ID); err != nil {
		t.Fatal(err)
	}
	if err = first.AbortBatch(t.Context(), aborted.ID); err != nil {
		t.Fatalf("idempotent AbortBatch() = %v", err)
	}
	if _, err = second.Exchange(t.Context(), abortedLease, abortedLease.Audience); err != nil {
		t.Fatalf("aborted reservation did not release lease: %v", err)
	}

	valid, _ := first.Issue(t.Context(), "runner:atomic", time.Minute, true, sandbox.SecretMaterial{"TOKEN": []byte("valid")})
	missing := valid
	missing.LeaseID = "lease_missing"
	if _, err = first.PrepareBatch(t.Context(), []sandbox.SecretLeaseRef{valid, missing}); !errors.Is(err, sandbox.ErrSecretLeaseNotFound) {
		t.Fatalf("PrepareBatch(missing) = %v", err)
	}
	if _, err = second.Exchange(t.Context(), valid, valid.Audience); err != nil {
		t.Fatalf("failed batch reserved or consumed valid lease: %v", err)
	}
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := pgtest.Isolated(t)
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("secretlease_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
