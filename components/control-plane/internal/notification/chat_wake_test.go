package notification

import (
	"context"
	"errors"
	"testing"
	"time"
)

// token 事件只唤醒自己的会话，保持控制台目录水位不变；事务回滚不投递唤醒。
func TestPostgresChatWakeDoesNotInvalidateTopic(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	first, closeFirst, err := service.SubscribeWake(t.Context(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	defer closeFirst()
	second, closeSecond, err := service.SubscribeWake(t.Context(), "c2")
	if err != nil {
		t.Fatal(err)
	}
	defer closeSecond()
	execSQL(t, pool, `INSERT INTO workspace_agent_turns VALUES('t1','c1'),('t2','c2')`)
	execSQL(t, pool, `INSERT INTO workspace_agent_events(turn_id,payload) SELECT 't1','{}'::jsonb FROM generate_series(1,100)`)
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("missing chat wake")
	}
	select {
	case <-second:
		t.Fatal("cross-conversation wake")
	default:
	}
	if got := readSnapshot(t, service, scopeA); got.Versions["chat.conversations"] != "0" {
		t.Fatal(got)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,payload) VALUES('t2','{}')`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 同连接的后续 COMMIT 作为 barrier：收到它后，前序回滚不可能迟到为 c2 唤醒。
	execSQL(t, pool, `INSERT INTO workspace_agent_events(turn_id,payload) VALUES('t1','{"barrier":true}')`)
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("barrier missing")
	}
	select {
	case <-second:
		t.Fatal("rollback emitted chat wake")
	default:
	}
}

func TestNotificationInvalidInputsAndWakeLifecycle(t *testing.T) {
	if _, err := NewService(nil, Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	pool := notificationPool(t)
	if _, err := NewService(pool, Options{MaxSubscriptions: -1}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	service, err := NewService(pool, Options{MaxSubscriptions: 1})
	if err != nil {
		t.Fatal(err)
	}
	service.Close()
	if _, _, err = service.SubscribeWake(t.Context(), "c"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err = service.Subscribe(t.Context(), scopeA); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err = service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if err = service.Start(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, _, err = service.SubscribeWake(t.Context(), ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	wake, release, err := service.SubscribeWake(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.SubscribeWake(t.Context(), "c"); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	cancel()
	release()
	release()
	if _, ok := <-wake; ok {
		t.Fatal("canceled wake remains open")
	}
	if _, err = service.ReadSnapshot(t.Context(), Scope{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = service.Subscribe(t.Context(), Scope{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err = service.Observe(t.Context(), scopeA, "chat.projects", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err = service.SetScopeModes(scopeA, map[string]string{"chat.projects": "invalid"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err = service.SetScopeModes(scopeA, map[string]string{"chat.projects": "legacy"}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err = service.SetTopicEnabled(t.Context(), "unknown", false); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
