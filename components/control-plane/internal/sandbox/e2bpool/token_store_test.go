package e2bpool

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type testAEADCipher struct {
	version string
	key     [32]byte
}

func (c *testAEADCipher) Version() string { return c.version }

func (c *testAEADCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, aad)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (c *testAEADCipher) Unwrap(_ context.Context, version, encoded string, aad []byte) ([]byte, error) {
	if version != c.version {
		return nil, errors.New("version mismatch")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("short ciphertext")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], aad)
}

type storedTokenRow struct {
	version    string
	ciphertext string
	domain     string
	updatedAt  time.Time
}

type fakeTokenPG struct {
	rows        map[string]storedTokenRow
	nowFn       func() time.Time
	staleBefore []time.Time
}

func (f *fakeTokenPG) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	now := time.Now().UTC()
	if f.nowFn != nil {
		now = f.nowFn()
	}
	switch {
	case strings.Contains(sql, "INSERT INTO e2b_sandbox_tokens") && len(args) >= 5:
		k := sandboxTokenKey(args[0].(string), args[1].(string))
		f.rows[k] = storedTokenRow{
			version:    args[2].(string),
			ciphertext: args[3].(string),
			domain:     args[4].(string),
			updatedAt:  now,
		}
	case strings.Contains(sql, "DELETE FROM e2b_sandbox_tokens WHERE updated_at") && len(args) >= 1:
		cutoff := args[0].(time.Time)
		f.staleBefore = append(f.staleBefore, cutoff)
		for k, row := range f.rows {
			if row.updatedAt.Before(cutoff) {
				delete(f.rows, k)
			}
		}
	case strings.Contains(sql, "DELETE FROM e2b_sandbox_tokens") && len(args) >= 2:
		delete(f.rows, sandboxTokenKey(args[0].(string), args[1].(string)))
	}
	return pgconn.NewCommandTag("OK"), nil
}

func (f *fakeTokenPG) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	if len(args) < 2 {
		return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
	}
	row, ok := f.rows[sandboxTokenKey(args[0].(string), args[1].(string))]
	if !ok {
		return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
	}
	return fakeRow{scanFn: func(dest ...any) error {
		*(dest[0].(*string)) = row.version
		*(dest[1].(*string)) = row.ciphertext
		*(dest[2].(*string)) = row.domain
		return nil
	}}
}

func TestPostgresTokenStoreAndPoolRecovery(t *testing.T) {
	t.Parallel()

	var key [32]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipherImpl := &testAEADCipher{version: "v1", key: key}
	db := &fakeTokenPG{rows: make(map[string]storedTokenRow)}
	store, err := NewPostgresTokenStore(nil, cipherImpl)
	if err != nil {
		t.Fatalf("NewPostgresTokenStore: %v", err)
	}
	store.query = db

	cfg := ClusterConfig{
		ClusterID:       "e2b-task",
		DefaultTemplate: "tpl-task",
		ClientConfig:    e2bclient.Config{APIURL: "https://api.e2b.example", SandboxDomain: "sandbox.example"},
	}
	poolA, err := NewPool(cfg)
	if err != nil {
		t.Fatalf("NewPool A: %v", err)
	}
	poolA.SetTokenStore(store)
	poolA.RememberSandbox(t.Context(), "e2b-task", e2bclient.Sandbox{
		SandboxID:          "sbx-42",
		Domain:             "custom.sandbox.example",
		EnvdAccessToken:    "secret-envd-token",
		TrafficAccessToken: "secret-traffic-token",
	})

	row, ok := db.rows[sandboxTokenKey("e2b-task", "sbx-42")]
	if !ok || strings.Contains(row.ciphertext, "secret-envd-token") || strings.Contains(row.ciphertext, "secret-traffic-token") {
		t.Fatalf("expected AEAD ciphertext without plaintext tokens, got %#v ok=%v", row, ok)
	}

	// Simulate control-plane restart: fresh Pool with empty memory map reads from TokenStore.
	poolB, err := NewPool(cfg)
	if err != nil {
		t.Fatalf("NewPool B: %v", err)
	}
	poolB.SetTokenStore(store)
	target := poolB.ResolveEnvdTarget(t.Context(), "e2b-task", "sbx-42")
	if target.EnvdAccessToken != "secret-envd-token" || target.TrafficAccessToken != "secret-traffic-token" || target.Domain != "custom.sandbox.example" {
		t.Fatalf("unexpected recovered target: %#v", target)
	}

	// AAD binds ciphertext to (clusterID, sandboxID).
	if _, found, err := store.LoadToken(t.Context(), "other-cluster", "sbx-42"); err != nil || found {
		t.Fatalf("expected cross-cluster lookup miss, got found=%v err=%v", found, err)
	}
	db.rows[sandboxTokenKey("other-cluster", "sbx-42")] = row
	if _, _, err := store.LoadToken(t.Context(), "other-cluster", "sbx-42"); err == nil {
		t.Fatal("expected AAD tamper/cross-cluster error")
	}

	// Deletion clears both cache and DB row.
	poolB.ForgetSandbox(t.Context(), "e2b-task", "sbx-42")
	if _, exists := db.rows[sandboxTokenKey("e2b-task", "sbx-42")]; exists {
		t.Fatal("expected DeleteToken to remove persisted ciphertext row")
	}
	if _, err := NewPostgresTokenStore(nil, nil); err == nil {
		t.Fatal("expected error with nil cipher")
	}
}

func TestPoolPruneStaleMemoryCapAndDBTokens(t *testing.T) {
	t.Parallel()

	var key [32]byte
	for i := range key {
		key[i] = byte(i + 7)
	}
	cipherImpl := &testAEADCipher{version: "v1", key: key}
	fakeNow := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	db := &fakeTokenPG{
		rows:  make(map[string]storedTokenRow),
		nowFn: func() time.Time { return fakeNow },
	}
	store, err := NewPostgresTokenStore(nil, cipherImpl)
	if err != nil {
		t.Fatalf("NewPostgresTokenStore: %v", err)
	}
	store.query = db

	pool, err := NewPool(ClusterConfig{
		ClusterID:       "e2b-prune",
		DefaultTemplate: "tpl",
		ClientConfig:    e2bclient.Config{APIURL: "https://api.e2b.example", SandboxDomain: "sandbox.example"},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.now = func() time.Time { return fakeNow }
	pool.SetTokenStore(store)

	// Remember > 4096 entries at fakeNow so memory cache cap eviction is triggered cleanly.
	for i := range 4100 {
		pool.RememberSandbox(t.Context(), "e2b-prune", e2bclient.Sandbox{
			SandboxID:       "sbx-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String(),
			EnvdAccessToken: "tok",
		})
	}
	// Prune with large memoryMaxAge so only cache cap (>4096) trims the excess 4 entries.
	pool.PruneStale(t.Context(), fakeNow, 24*time.Hour, 0)
	if len(pool.sandboxes) != maxSandboxCacheEntries {
		t.Fatalf("expected cache capped at %d, got %d", maxSandboxCacheEntries, len(pool.sandboxes))
	}

	// Advancing time past memoryMaxAge & dbMaxAge clears both memory map and stale DB rows.
	pool.PruneStale(t.Context(), fakeNow.Add(2*time.Hour), time.Hour, time.Hour)
	if len(pool.sandboxes) != 0 {
		t.Fatalf("expected stale memory cache emptied, got %d", len(pool.sandboxes))
	}
	if len(db.rows) != 0 || len(db.staleBefore) != 1 {
		t.Fatalf("expected stale DB tokens deleted once, rows=%d staleCalls=%d", len(db.rows), len(db.staleBefore))
	}
}
