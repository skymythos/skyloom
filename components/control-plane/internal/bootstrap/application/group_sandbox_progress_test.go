package application

import (
	"errors"
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestGroupProgressHoldsAliasAndCanonicalLocksBeforeObjectWrite(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	alias, err := f.service.Create(t.Context(), f.p, groups.CreateRequest{Name: "old group", WorkspaceID: f.q.WorkspaceID, IdempotencyKey: "old-group"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.pool.Exec(t.Context(), `INSERT INTO fusion_group_aliases(alias_group_id,group_id,canonical_audience_revision) VALUES($1,$2,1)`, alias.ID, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	intent := groupExecutionIntent{ID: "alias-progress", GroupID: alias.ID, OwnerID: f.p.SubjectID, WorkspaceID: f.q.WorkspaceID, NativeKey: "alias-progress", Fingerprint: "digest"}
	if err = store.SaveIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	calls := 0
	write := func(pgx.Tx) error {
		calls++
		for _, id := range []string{alias.ID, f.g.ID} {
			_, err := store.pool.Exec(t.Context(), `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE NOWAIT`, id)
			var pgerr *pgconn.PgError
			if !errors.As(err, &pgerr) || pgerr.Code != "55P03" {
				t.Fatalf("object writer did not lock %s: %v", id, err)
			}
		}
		return nil
	}
	if err = store.progressWrite(t.Context(), intent.ID, write); err != nil {
		t.Fatal(err)
	}
	if _, err = store.pool.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.g.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.progressWrite(t.Context(), intent.ID, write); !errors.Is(err, groups.ErrForbidden) || calls != 1 {
		t.Fatalf("late object Put executed: calls=%d err=%v", calls, err)
	}
}
