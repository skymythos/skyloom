package application

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestDissolvedGroupExecutionFenceRejectsLateReceiptsAndCards(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	v := groupExecutionIntent{ID: "fenced-execution", OwnerID: f.p.SubjectID, WorkspaceID: f.q.WorkspaceID, GroupID: f.g.ID, ConversationID: "fenced-conversation", NativeKey: "fenced-key", Fingerprint: "digest"}
	if err := store.RegisterConversation(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveIntent(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(t.Context(), `INSERT INTO fusion_group_execution_cards(execution_id,body_key,body_digest) VALUES($1,'body','digest')`, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.g.ID); err != nil {
		t.Fatal(err)
	}
	assertGroupFenceRejected(t, store.RegisterConversation(t.Context(), v))
	assertGroupFenceRejected(t, store.SaveIntent(t.Context(), v))
	for _, query := range []string{
		`UPDATE fusion_group_executions SET turn_id='late' WHERE id=$1`,
		`UPDATE fusion_group_execution_cards SET body_key='late' WHERE execution_id=$1`,
		`UPDATE fusion_group_execution_conversations SET employee_id='late' WHERE conversation_id='fenced-conversation' AND $1<>''`,
	} {
		_, err := store.pool.Exec(t.Context(), query, v.ID)
		assertGroupFenceRejected(t, err)
	}
	if err := (groupSandboxCleaner{pool: store.pool}).deleteExecutionRows(t.Context(), []string{f.g.ID}); err != nil {
		t.Fatal(err)
	}
	assertGroupFenceRejected(t, store.RegisterConversation(t.Context(), v))
	assertGroupFenceRejected(t, store.SaveIntent(t.Context(), v))
	var count int
	if err := store.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM fusion_group_executions)+(SELECT count(*) FROM fusion_group_execution_conversations)+(SELECT count(*) FROM fusion_group_execution_cards)`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("late data resurrected: %d %v", count, err)
	}
}

func assertGroupFenceRejected(t *testing.T, err error) {
	t.Helper()
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.Code != "23514" {
		t.Fatalf("expected durable group fence, got %v", err)
	}
}
