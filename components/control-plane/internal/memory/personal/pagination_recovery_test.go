package personalmemory_test

import (
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNativeDeliveryRecoversLastPageAfterBusinessRollbackBeyondOneThousand(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	recStore, err := records.New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	memStore := memstore.New()
	request := nativeRequest()
	abort := errors.New("business receipt rollback")
	var identifier string
	err = recStore.WithLock(t.Context(), "outer-rollback", func(tx *records.Store) error {
		eng, err := memory.NewStoreEngine(memStore, tx)
		if err != nil {
			return err
		}
		drafts, err := eng.Distill(t.Context(), request)
		if err != nil {
			return err
		}
		identifier = drafts[0].NativeID
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	doc, err := memStore.GetByID(t.Context(), scope, identifier)
	if err != nil {
		t.Fatal(err)
	}
	doc.BodyMarkdown = "Manual correction"
	doc.Enabled = false
	doc.Metadata["enabled"] = false
	updated, err := memStore.Upsert(t.Context(), store.UpsertCommand{Scope: scope, ExpectedRevision: doc.Revision, Document: doc})
	if err != nil {
		t.Fatal(err)
	}
	seedBeforeRecoveryTarget(t, memStore, scope, updated)
	eng, err := memory.NewStoreEngine(memStore, recStore)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := eng.Distill(t.Context(), request)
	if err != nil || len(recovered) != 1 || recovered[0].NativeID != identifier || recovered[0].Content != "Manual correction" {
		t.Fatalf("incomplete recovery: %+v %v", recovered, err)
	}
	count := 0
	cursor := ""
	for {
		page, err := memStore.ListPage(t.Context(), scope, store.ListQuery{Cursor: cursor, Size: store.DefaultListPageSize, IncludeHidden: true})
		if err != nil {
			t.Fatal(err)
		}
		count += len(page.Items)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if count != 1106 {
		t.Fatalf("recovery duplicated/dropped memory: count=%d", count)
	}
}

func seedBeforeRecoveryTarget(t *testing.T, s store.Store, scope store.Scope, target store.Document) {
	t.Helper()
	id := uuid.MustParse(target.ID)
	upper := new(big.Int).SetBytes(id[:])
	for index := int64(1); index <= 1105; index++ {
		var previous uuid.UUID
		new(big.Int).Sub(upper, big.NewInt(index)).FillBytes(previous[:])
		if _, err := s.Upsert(t.Context(), store.UpsertCommand{
			Scope: scope,
			Document: store.Document{
				ID:           previous.String(),
				Level:        store.LevelTopic,
				VirtualPath:  fmt.Sprintf("topics/seed-%d.md", index),
				Title:        "unrelated",
				Status:       store.StatusActive,
				Enabled:      true,
				BodyMarkdown: "ordinary",
				Metadata:     map[string]any{"delivery_id": "unrelated"},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
}
