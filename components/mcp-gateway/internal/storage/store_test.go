package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMemoryCASAndCopies(t *testing.T) {
	m := NewMemory()
	ctx := t.Context()
	if _, err := m.Get(ctx, "key"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"secret":"value"}`)
	if err := m.Put(ctx, "key", raw, 0); err != nil {
		t.Fatal(err)
	}
	raw[0] = '!'
	r, _ := m.Get(ctx, "key")
	r.Value[0] = '!'
	r, _ = m.Get(ctx, "key")
	if !json.Valid(r.Value) {
		t.Fatal("mutable storage alias")
	}
	if err := m.Put(ctx, "key", json.RawMessage(`{}`), 0); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := m.Put(ctx, "key", json.RawMessage(`{}`), 1); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Get(canceled, "key"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := m.Put(canceled, "key", raw, 2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPostgresEncryptionCASAndTamper(t *testing.T) {
	dsn := os.Getenv("FUSION_MCP_GATEWAY_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("FUSION_TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("requires isolated Gateway test PostgreSQL")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	key := bytes.Repeat([]byte("k"), 32)
	s, err := NewPostgres(t.Context(), pool, key)
	if err != nil {
		t.Fatal(err)
	}
	id := "test:" + time.Now().UTC().Format("150405.000000000")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM mcp_gateway_records WHERE record_key IN ($1,$2)`, id, id+":copy")
	})
	if _, err = s.Get(t.Context(), id); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	value := json.RawMessage(`{"token":"secret-not-in-database"}`)
	if err = s.Put(t.Context(), id, value, 0); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), id)
	if err != nil || r.Version != 1 || !bytes.Equal(r.Value, value) {
		t.Fatal(r, err)
	}
	var encrypted []byte
	if err = pool.QueryRow(t.Context(), `SELECT ciphertext FROM mcp_gateway_records WHERE record_key=$1`, id).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte("secret-not-in-database")) {
		t.Fatal("plaintext token persisted")
	}
	if err = s.Put(t.Context(), id, value, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate create", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- s.Put(t.Context(), id, value, 1) })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal("CAS winners", success)
	}
	if err = s.Put(t.Context(), id, value, 1); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	wrong, err := NewPostgres(t.Context(), pool, bytes.Repeat([]byte("z"), 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrong.Get(t.Context(), id); err == nil {
		t.Fatal("wrong key accepted")
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO mcp_gateway_records(record_key,revision,ciphertext) SELECT $2,revision,ciphertext FROM mcp_gateway_records WHERE record_key=$1`, id, id+":copy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(t.Context(), id+":copy"); err == nil {
		t.Fatal("AAD not bound to record")
	}
	if _, err = s.open(id, 1, []byte("short")); err == nil {
		t.Fatal("invalid ciphertext")
	}
	for _, bad := range []json.RawMessage{nil, []byte("bad")} {
		if err = s.Put(t.Context(), id, bad, 2); err == nil {
			t.Fatal("invalid JSON")
		}
	}
	if _, err = NewPostgres(t.Context(), nil, key); err == nil {
		t.Fatal("nil pool accepted")
	}
	if _, err = NewPostgres(t.Context(), pool, []byte("short")); err == nil {
		t.Fatal("bad key accepted")
	}
}
