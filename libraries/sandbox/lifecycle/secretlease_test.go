package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemorySecretLeaseBrokerExchangesOnceForExactAudience(t *testing.T) {
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	broker := NewMemorySecretLeaseBroker(func() time.Time { return now })
	material := SecretMaterial{"TOKEN": []byte("not-logged")}
	lease, err := broker.Issue(context.Background(), "runner:sandbox-42", time.Minute, true, material)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	material["TOKEN"][0] = 'X'
	if len(lease.Bindings) != 1 || lease.Bindings[0] != "TOKEN" {
		t.Fatalf("lease bindings = %#v", lease.Bindings)
	}
	tampered := lease
	tampered.Bindings = []string{"PASSWORD"}
	if _, err := broker.Exchange(context.Background(), tampered, "runner:sandbox-42"); !errors.Is(err, ErrSecretLeaseNotFound) {
		t.Fatalf("Exchange(tampered bindings) error = %v, want ErrSecretLeaseNotFound", err)
	}

	if _, err := broker.Exchange(context.Background(), lease, "materializer:sandbox-42"); !errors.Is(err, ErrSecretLeaseAudience) {
		t.Fatalf("Exchange(wrong audience) error = %v, want ErrSecretLeaseAudience", err)
	}
	resolved, err := broker.Exchange(context.Background(), lease, "runner:sandbox-42")
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	if got := string(resolved["TOKEN"]); got != "not-logged" {
		t.Fatalf("resolved TOKEN = %q", got)
	}
	resolved["TOKEN"][0] = 'X'
	if _, err := broker.Exchange(context.Background(), lease, "runner:sandbox-42"); !errors.Is(err, ErrSecretLeaseConsumed) {
		t.Fatalf("Exchange(replay) error = %v, want ErrSecretLeaseConsumed", err)
	}
}

func TestMemorySecretLeaseBrokerPrepareDoesNotConsumeBeforeCommit(t *testing.T) {
	broker := NewMemorySecretLeaseBroker(time.Now)
	lease, _ := broker.Issue(t.Context(), "runner:sandbox", time.Minute, true, SecretMaterial{"TOKEN": []byte("secret")})
	prepared, err := broker.PrepareBatch(t.Context(), []SecretLeaseRef{lease})
	if err != nil || string(prepared.Materials[0]["TOKEN"]) != "secret" {
		t.Fatalf("PrepareBatch() = %#v, %v", prepared, err)
	}
	if _, err := broker.Exchange(t.Context(), lease, lease.Audience); !errors.Is(err, ErrSecretLeaseConsumed) {
		t.Fatalf("reserved lease was concurrently exchangeable: %v", err)
	}
	if err := broker.AbortBatch(t.Context(), prepared.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.Exchange(t.Context(), lease, lease.Audience); err != nil {
		t.Fatalf("AbortBatch did not release reservation: %v", err)
	}
}

func TestMemorySecretLeaseBrokerRejectsExpiredAndRevokedLeases(t *testing.T) {
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	broker := NewMemorySecretLeaseBroker(func() time.Time { return now })

	expired, err := broker.Issue(context.Background(), "git:sandbox-42", time.Second, false, SecretMaterial{"PASSWORD": []byte("secret")})
	if err != nil {
		t.Fatalf("Issue(expiring) error = %v", err)
	}
	now = now.Add(2 * time.Second)
	if _, err := broker.Exchange(context.Background(), expired, "git:sandbox-42"); !errors.Is(err, ErrSecretLeaseExpired) {
		t.Fatalf("Exchange(expired) error = %v, want ErrSecretLeaseExpired", err)
	}

	active, err := broker.Issue(context.Background(), "mcp:github", time.Minute, false, SecretMaterial{"TOKEN": []byte("secret")})
	if err != nil {
		t.Fatalf("Issue(active) error = %v", err)
	}
	if err := broker.Revoke(context.Background(), active.LeaseID); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if err := broker.Revoke(context.Background(), active.LeaseID); err != nil {
		t.Fatalf("Revoke(idempotent) error = %v", err)
	}
	if _, err := broker.Exchange(context.Background(), active, "mcp:github"); !errors.Is(err, ErrSecretLeaseRevoked) {
		t.Fatalf("Exchange(revoked) error = %v, want ErrSecretLeaseRevoked", err)
	}
}

func TestMemorySecretLeaseBrokerValidatesIssueWithoutLeakingMaterial(t *testing.T) {
	broker := NewMemorySecretLeaseBroker(time.Now)
	tests := []struct {
		name     string
		audience string
		ttl      time.Duration
		material SecretMaterial
	}{
		{name: "missing audience", ttl: time.Minute, material: SecretMaterial{"TOKEN": []byte("secret")}},
		{name: "invalid ttl", audience: "runner:task", material: SecretMaterial{"TOKEN": []byte("secret")}},
		{name: "empty material", audience: "runner:task", ttl: time.Minute, material: SecretMaterial{}},
		{name: "empty value", audience: "runner:task", ttl: time.Minute, material: SecretMaterial{"TOKEN": nil}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := broker.Issue(context.Background(), test.audience, test.ttl, true, test.material)
			if err == nil {
				t.Fatal("Issue() error = nil")
			}
			if got := err.Error(); got == "secret" || got == "TOKEN=secret" {
				t.Fatalf("Issue() leaked secret in error: %q", got)
			}
		})
	}
}
