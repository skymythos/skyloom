package agentconversation

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// 只在已提交后发信号：readOnly 快照不能使自己的 watch 忙循环，回滚不能误称提交。
func TestStateDriverSignalsCommittedTransactionsAndPreparedAutocommit(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if err := store.db.PingContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Accept(t.Context(), fixture("prepared"), "key"); err != nil {
		t.Fatal(err)
	}
	wake := store.stateChanges.subscribe()
	stateSnapshot(t, store)
	assertNoStateWake(t, wake)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`UPDATE conversations SET deleted=1 WHERE id='prepared'`); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, wake)
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, wake)
	statement, err := store.db.Prepare(`UPDATE conversations SET document=json_set(document,'$.title',?) WHERE id='prepared'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = statement.Close() }()
	if _, err = statement.Exec("new title"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("prepared auto commit did not wake")
	}
	wake = store.stateChanges.subscribe()
	if _, err = store.db.Exec(`invalid SQL statement`); err == nil {
		t.Fatal("invalid SQL succeeded")
	}
	assertNoStateWake(t, wake)
}

func TestStateWatchReturnsWhenStoreCloses(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	after := stateSnapshot(t, store)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := store.WatchStateChanges(ctx, "workspace", after)
		finished <- err
	}()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err == nil || ctx.Err() != nil {
		t.Fatalf("closed store retained watcher: %v", err)
	}
}

func assertNoStateWake(t *testing.T, wake <-chan struct{}) {
	t.Helper()
	select {
	case <-wake:
		t.Fatal("uncommitted/readOnly operation woke subscribers")
	default:
	}
}

func TestStateWatchIdleReturnsSnapshotAndPreparedReturningWakes(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("prepared-query"), "key"); err != nil {
		t.Fatal(err)
	}
	before := stateSnapshot(t, store)
	current, err := store.watchStateChanges(t.Context(), "workspace", before, time.Millisecond)
	if err != nil || !reflect.DeepEqual(before, current) {
		t.Fatalf("idle snapshot: %+v %v", current, err)
	}
	statement, err := store.db.Prepare(`UPDATE conversations SET deleted=1 WHERE id='prepared-query' RETURNING id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = statement.Close() }()
	wake := store.stateChanges.subscribe()
	var id string
	if err = statement.QueryRow().Scan(&id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("prepared returning did not wake")
	}
}

// 版本耗尽必须拒绝整笔事务，不能业务成功而水位无法前进。
func TestStateVersionOverflowRollsBackBusinessWrite(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("overflow"), "key"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE local_state_versions SET version=9223372036854775807 WHERE topic='chat.conversations'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rename(t.Context(), "workspace", "overflow", "changed"); err == nil {
		t.Fatal("overflow accepted business write")
	}
	conversation, err := store.Binding(t.Context(), "workspace", "overflow")
	if err != nil || conversation.Title == "changed" {
		t.Fatalf("overflow leaked business write: %+v %v", conversation, err)
	}
}
