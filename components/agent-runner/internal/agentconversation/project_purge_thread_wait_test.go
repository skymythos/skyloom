package agentconversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectPurgeCancelsThreadWaitingBehindOtherProject(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	first, parent, workspace := threadFixture(t, s)
	target, targetParent := queuedPurgeThreadProject(t, s)
	entered, releaseFirst := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(releaseFirst) }) }
	defer release()
	workspace.prepare = func(ctx context.Context, thread api.Thread) (api.Thread, error) {
		if thread.ProjectID != first.ID {
			t.Error("canceled target reached directory preparation")
			return thread, errors.New("unexpected target preparation")
		}
		close(entered)
		select {
		case <-releaseFirst:
		case <-ctx.Done():
			t.Error("unrelated project's preparation was canceled")
		}
		return thread, nil
	}
	firstFinished := make(chan error, 1)
	go func() {
		_, err := s.ThreadOperation(t.Context(), threadCreateRequest(first, parent, "first-preparing"))
		firstFinished <- err
	}()
	<-entered
	targetFinished := make(chan error, 1)
	go func() {
		_, err := s.ThreadOperation(t.Context(), threadCreateRequest(target, targetParent, "target-waiting"))
		targetFinished <- err
	}()
	waitPurgeThreadRegistration(t, s, target)
	target = archivePurgeFixture(t, s, target)
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result, err := s.ProjectOperation(ctx, purgeRequest(target))
	if err != nil || !result.(api.ProjectPurgeResult).Purged {
		t.Fatalf("target purge waited for unrelated preparation: %#v %v", result, err)
	}
	if err = <-targetFinished; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued target did not return cancellation: %v", err)
	}
	select {
	case err = <-firstFinished:
		t.Fatalf("unrelated preparation ended before release: %v", err)
	default:
	}
	release()
	if err = <-firstFinished; err != nil {
		t.Fatal(err)
	}
}

func queuedPurgeThreadProject(t *testing.T, s *Store) (api.Project, api.Conversation) {
	t.Helper()
	project := createProjectFixture(t, s, "queued-target")
	parent := fixture("queued-target-parent").Conversation
	parent.ProjectID, parent.EnvironmentGeneration = project.ID, 7
	parent, err := s.Prepare(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	return currentProjectFixture(t, s, project.ID), parent
}

func waitPurgeThreadRegistration(t *testing.T, s *Store, project api.Project) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		s.threadTasks.mu.Lock()
		registered := len(s.threadTasks.active[projectThreadScope{project.WorkspaceID, project.ID}]) > 0
		s.threadTasks.mu.Unlock()
		if registered {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("target did not queue behind the unrelated Thread operation")
		case <-ticker.C:
		}
	}
}
