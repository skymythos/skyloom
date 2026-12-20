package remotetask

import (
	"context"
	"errors"
	"testing"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
)

func TestResumeRetryGitIdentityConflictRejectsAndTransientRemainsPending(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status string
	}{
		{gitconnector.ErrRevisionConflict, "rejected"},
		{context.DeadlineExceeded, "pending"},
	} {
		manager, runner, journal, _, _ := resumeRecoveryFixture(t)
		runner.unavailable = true
		if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
			t.Fatal(err)
		}
		manager.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{}, tc.err
		}
		err := manager.ResumeStage(t.Context(), resumeInput())
		if tc.status == "rejected" && !errors.Is(err, ErrStageNotResumable) {
			t.Fatal(err)
		}
		command, getErr := journal.Get(t.Context(), resumeKey())
		if getErr != nil || command.Status != tc.status || len(runner.requests()) != 1 {
			t.Fatalf("command=%+v err=%v", command, getErr)
		}
	}
}

func TestResumeRetryTransientAuthorizationPreservesIntent(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.unavailable = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	manager.authorizeCreation = nil
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	command, err := journal.Get(t.Context(), resumeKey())
	if err != nil || command.Status != "pending" || len(runner.requests()) != 1 {
		t.Fatalf("command=%+v err=%v", command, err)
	}
}

func TestResumeBeforeAcceptAuthorizationAndGitFailure(t *testing.T) {
	for _, mode := range []string{"auth_unavailable", "forbidden", "git"} {
		manager, runner, journal, _, _ := resumeRecoveryFixture(t)
		switch mode {
		case "auth_unavailable":
			manager.authorizeCreation = nil
		case "forbidden":
			manager.authorizeCreation = func(ctx context.Context, _ CreateRequest) (context.Context, error) {
				return ctx, taskpolicy.ErrForbidden
			}
		case "git":
			manager.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
				return gitconnector.ResolvedCredential{}, gitconnector.ErrNotFound
			}
		}
		if err := manager.ResumeStage(t.Context(), resumeInput()); err == nil {
			t.Fatalf("%s accepted", mode)
		}
		if _, err := journal.Get(t.Context(), resumeKey()); !errors.Is(err, recovery.ErrNotFound) {
			t.Fatalf("%s persisted: %v", mode, err)
		}
		if len(runner.requests()) != 0 {
			t.Fatal("failure dispatched")
		}
	}
}

func TestResumePendingCannotRunAgainstDeletedTaskOrLaterGeneration(t *testing.T) {
	for _, mode := range []string{"deleted", "generation"} {
		manager, runner, journal, _, _ := resumeRecoveryFixture(t)
		runner.unavailable = true
		if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
			t.Fatal(err)
		}
		record := manager.records[resumeInput().TaskID]
		if mode == "deleted" {
			record.SandboxDeleted = true
		} else {
			record.ActiveExecutionGeneration = 6
		}
		manager.records[record.TaskID] = record
		if err := manager.ResumeStage(t.Context(), resumeInput()); err == nil {
			t.Fatal("unsafe intent ran")
		}
		command, err := journal.Get(t.Context(), resumeKey())
		if err != nil || command.Status != "rejected" || len(runner.requests()) != 1 {
			t.Fatalf("command=%+v err=%v", command, err)
		}
	}
}
