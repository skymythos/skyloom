package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"testing"
	"time"
)

func TestProjectDispatchLegacyProjectRejectsInvalidPathsBeforePersistence(t *testing.T) {
	for _, paths := range [][]string{
		{"/tmp/repo"}, {"../repo"}, {"repo/../other"}, {"repo//other"}, {"repo/"}, {"repo/.git"}, {"repo/.fusion"},
		{"repo\\other"}, {"repo\x00other"}, {strings.Repeat("a", 129)}, {"repo", "repo"},
		{"repo", "repo/sub"}, {"repo", "repo-other", "repo/sub"}, {"repo/sub", "repo"},
	} {
		t.Run(strings.Join(paths, ","), func(t *testing.T) {
			f, store, repo, q := dispatchRecoveryFixture(t)
			repo.missingThread, q.ExistingThreadID = true, ""
			q.Repositories = paths
			if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrInvalid) {
				t.Fatalf("invalid checkout scope accepted: %q err=%v", paths, err)
			}
			if len(store.Records) != 0 || repo.createCalls != 0 {
				t.Fatal("invalid paths produced persistent work")
			}
		})
	}
}

func TestProjectDispatchLegacyInvalidFrozenPathDoesNotCreateThread(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	repo.missingThread, q.ExistingThreadID = true, ""
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	store.Mu.Lock()
	record := store.Records[op.ID]
	record.Operation.Repositories = []string{"../repo"}
	record.Operation.Phase = "preparing_thread"
	record.AvailableAt = time.Time{}
	store.Records[op.ID] = record
	store.Mu.Unlock()
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid frozen path was not rejected: %v", err)
	}
	current, _ := store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "blocked" || current.Operation.Repositories[0] != "../repo" || current.Operation.RequestSHA256 != op.RequestSHA256 || repo.createCalls != 0 {
		t.Fatalf("invalid frozen scope was changed or executed: %+v", current.Operation)
	}
}

func TestProjectDispatchLegacyProjectAcceptsIndependentCheckoutPaths(t *testing.T) {
	f, _, repo, q := dispatchRecoveryFixture(t)
	repo.missingThread, q.ExistingThreadID = true, ""
	q.Repositories = []string{"repo-b/Skills", "repo-a/skills", "legacy", ".github"}
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || strings.Join(op.Repositories, ",") != ".github,legacy,repo-a/skills,repo-b/Skills" {
		t.Fatalf("independent checkout scopes rejected: %+v err=%v", op, err)
	}
}
