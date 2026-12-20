package assetlibrary_test

import (
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresNamespaceGuardSerializesCrossServiceWithOneConnection(t *testing.T) {
	first, owner, pool := savedPostgresFixture(t)
	config := pool.Config().Copy()
	config.MaxConns = 1
	config.MinConns = 0
	single, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(single.Close)
	repo, err := assetlibrary.NewPostgresRepository(single)
	if err != nil {
		t.Fatal(err)
	}
	second, err := assetlibrary.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	assertConcurrentNamespaceCreate(t, first, second, owner)
}
