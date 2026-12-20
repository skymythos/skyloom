package group

import (
	"context"
	"errors"
	"strings"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPostgresReadSnapshotAndRejectMalformedRecords(t *testing.T) {
	repo, pool := postgresRepository(t)
	if _, err := repo.Read(t.Context(), "absent"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		if err := session.Save(t.Context(), newFixtureRecord()); err != nil {
			return err
		}
		// A separate connection must read the committed checkpoint while the lifecycle lock is held.
		r, err := repo.Read(t.Context(), "group-a")
		if err == nil && r.EnvironmentID != "group-env-a" {
			t.Fatal("wrong snapshot")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := repo.List(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != "group-a" {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	for _, raw := range []string{`{"GroupChatID":"another"}`, `{"Generation":"invalid-number"}`} {
		if _, err = pool.Exec(t.Context(), "UPDATE group_sandboxes SET record=$1 WHERE group_chat_id='group-a'", raw); err != nil {
			t.Fatal(err)
		}
		if _, err = repo.Read(t.Context(), "group-a"); err == nil {
			t.Fatal("corrupt identity or schema accepted")
		}
	}
}

func TestPostgresSaveRejectsIdentityChangesAndInvalidCheckpoints(t *testing.T) {
	repo, _ := postgresRepository(t)
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		for _, r := range []Record{{GroupChatID: "other", EnvironmentID: "env"}, {GroupChatID: "group-a"}} {
			if err := session.Save(t.Context(), r); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid record=%+v err=%v", r, err)
			}
		}
		r := newFixtureRecord()
		if err := session.Save(t.Context(), r); err != nil {
			return err
		}
		r.EnvironmentID = "replacement"
		if err := session.Save(t.Context(), r); !errors.Is(err, ErrFenced) {
			t.Fatalf("environment changed: %v", err)
		}
		r.EnvironmentID = "group-env-a"
		r.State = Deleting
		if err := session.Save(t.Context(), r); err != nil {
			return err
		}
		r.State = Running
		if err := session.Save(t.Context(), r); !errors.Is(err, ErrFenced) {
			t.Fatalf("deletion fence lost: %v", err)
		}
		r.State = "invalid-state"
		if err := session.Save(t.Context(), r); err == nil {
			t.Fatal("database constraint ignored")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Read(t.Context(), "group-a")
	if err != nil || r.State != Deleting || r.EnvironmentID != "group-env-a" {
		t.Fatalf("checkpoint=%+v err=%v", r, err)
	}
}

func TestPostgresMissingSchemaAndCanceledPoolPropagateFailures(t *testing.T) {
	repo, pool := postgresRepository(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := repo.WithGroup(ctx, "group-a", func(Session) error { t.Error("entered canceled operation"); return nil }); err == nil {
		t.Fatal("cancellation ignored")
	}
	if err := repo.WithGroup(t.Context(), "", func(Session) error { return nil }); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "ALTER TABLE group_sandbox_operations RENAME TO hidden_operations"); err != nil {
		t.Fatal(err)
	}
	if err := repo.WithGroup(t.Context(), "group-a", func(Session) error { t.Error("entered without operation version"); return nil }); err == nil {
		t.Fatal("version failure ignored")
	}
	if _, err := pool.Exec(t.Context(), "ALTER TABLE hidden_operations RENAME TO group_sandbox_operations"); err != nil {
		t.Fatal(err)
	}
	if err := repo.WithGroup(t.Context(), "group-a", func(Session) error { return nil }); err != nil {
		t.Fatalf("failed version leaked lock: %v", err)
	}
	if _, err := pool.Exec(t.Context(), "DROP TABLE group_sandboxes"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.List(t.Context()); err == nil {
		t.Fatal("list failed silently")
	}
	if _, err := repo.Read(t.Context(), "group-a"); err == nil {
		t.Fatal("read failed silently")
	}
}

func TestPostgresLifecycleRejectsChangedVersionAndMissingOperation(t *testing.T) {
	repo, pool := postgresRepository(t)
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		operation := session.LifecycleContext(t.Context())
		if _, err := pool.Exec(t.Context(), "UPDATE group_sandbox_operations SET version=version+1 WHERE group_chat_id='group-a'"); err != nil {
			return err
		}
		if err := sandbox.CheckLifecycleOperation(operation); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
			t.Fatalf("old operation accepted: %v", err)
		}
		if _, err := pool.Exec(t.Context(), "DELETE FROM group_sandbox_operations WHERE group_chat_id='group-a'"); err != nil {
			return err
		}
		if err := sandbox.CheckLifecycleOperation(operation); err == nil {
			t.Fatal("missing operation accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPostgresLostAdvisoryLockDiscardsConnectionAndPreservesCallbackError(t *testing.T) {
	repo, _ := postgresRepository(t)
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		s := session.(*postgresSession)
		if _, err := s.conn.Exec(t.Context(), "SELECT pg_advisory_unlock_all()"); err != nil {
			return err
		}
		return errInjected
	})
	if !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "ownership lost") {
		t.Fatalf("lost lock error=%v", err)
	}
	if err = repo.WithGroup(t.Context(), "group-a", func(Session) error { return nil }); err != nil {
		t.Fatalf("connection recovery: %v", err)
	}
}
