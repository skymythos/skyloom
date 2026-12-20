package storage

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestConcurrentFirstStartupCreatesOneSchema(t *testing.T) {
	dsn := os.Getenv("FUSION_MCP_GATEWAY_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("FUSION_TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("requires isolated Gateway test PostgreSQL")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := pgx.Identifier{"gateway_startup_" + time.Now().Format("150405000000000")}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.WithoutCancel(t.Context()), "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var workers sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		workers.Go(func() {
			_, err := NewPostgres(t.Context(), pool, bytes.Repeat([]byte("k"), 32))
			results <- err
		})
	}
	workers.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal("concurrent startup failed", err)
		}
	}
}
