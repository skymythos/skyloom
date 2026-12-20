package employee

import (
	"context"
	"errors"
	"testing"
)

func TestPostgresStoresReportCanceledContext(t *testing.T) {
	store, _ := employeePostgresStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	checks := []struct {
		name string
		err  error
	}{
		{"transaction", store.Transaction(ctx, "alice", func(Transaction) error { return nil })},
		{"get", func() error { _, err := store.Get(ctx, "alice", "e1"); return err }()},
		{"visible get", func() error { _, err := store.GetVisible(ctx, "alice", []string{"ws"}, "e1"); return err }()},
		{"list", func() error { _, _, err := store.List(ctx, "alice", ListRequest{Page: 1, Size: 20}); return err }()},
		{"visible list", func() error {
			_, _, err := store.ListVisible(ctx, "alice", []string{"ws"}, ListRequest{Page: 1, Size: 20})
			return err
		}()},
		{"names", func() error { _, err := store.ResolveDisplayNames(ctx, []string{"e1"}); return err }()},
		{"share", store.SaveShare(ctx, "alice", "e1", "asset", "1.0.0", 1, 1, "alice")},
		{"feedback save", func() error { _, err := store.SaveFeedback(ctx, "alice", "k", "fp", Feedback{}); return err }()},
		{"feedback list", func() error { _, _, err := store.ListFeedback(ctx, "e1", "", 1, 20); return err }()},
		{"shared employee", func() error { _, err := store.FindSharedEmployee(ctx, "asset", "1.0.0"); return err }()},
	}
	for _, check := range checks {
		if !errors.Is(check.err, context.Canceled) {
			t.Fatalf("%s with canceled context = %v", check.name, check.err)
		}
	}
	cultivation, _ := cultivationPostgresStore(t)
	if _, err := cultivation.Load(ctx, "e1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cultivation load with canceled context = %v", err)
	}
	if err := cultivation.Transaction(ctx, "e1", func(CultivationTransaction) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cultivation transaction with canceled context = %v", err)
	}
}

func TestPostgresStoresRejectCorruptedJSON(t *testing.T) {
	store, pool := employeePostgresStore(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,configuration,created_at,updated_at)
		VALUES('bad','alice','professional','损坏','active',1,'"broken"'::jsonb,now(),now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "alice", "bad"); err == nil {
		t.Fatal("corrupted configuration loaded by Get")
	}
	if _, err := store.GetVisible(ctx, "alice", []string{"ws"}, "bad"); err == nil {
		t.Fatal("corrupted configuration loaded by GetVisible")
	}
	if _, _, err := store.List(ctx, "alice", ListRequest{Page: 1, Size: 20}); err == nil {
		t.Fatal("corrupted configuration loaded by List")
	}
	if _, _, err := store.ListVisible(ctx, "alice", []string{"ws"}, ListRequest{Page: 1, Size: 20}); err == nil {
		t.Fatal("corrupted configuration loaded by ListVisible")
	}

	cultivation, cpool := cultivationPostgresStore(t)
	if _, err := cpool.Exec(ctx, `INSERT INTO fusion_employee_cultivation(employee_id,materials,changes) VALUES('bad','[]','{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := cultivation.Load(ctx, "bad"); err == nil {
		t.Fatal("corrupted cultivation changes loaded successfully")
	}
}
