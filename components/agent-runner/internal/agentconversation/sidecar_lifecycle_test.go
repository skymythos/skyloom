package agentconversation

import (
	"context"
	"errors"
	"slices"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectArchiveStopsOnlyOwnedSidecarsAndReplayRecovers(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"project.update", "project.delete"} {
		t.Run(operation, func(t *testing.T) {
			s := openTest(t)
			p := createProjectFixture(t, s, "parent")
			a := projectConversationFixture(t, s, p.ID, "child")
			other := createProjectFixture(t, s, "other")
			projectConversationFixture(t, s, other.ID, "other-child")
			p, _ = s.project(t.Context(), s.db, p.WorkspaceID, p.ID, true)
			var stopped []string
			failure := errors.New("stop failed")
			stop := func(ctx context.Context, ws, id string) error {
				if err := s.AuthorizeExecution(ctx, ws, id); !errors.Is(err, ErrConflict) {
					t.Fatalf("archive must fence before stop: %v", err)
				}
				stopped = append(stopped, id)
				return failure
			}
			if err := s.ConfigureSidecarLifecycle(t.Context(), stop); err != nil {
				t.Fatal(err)
			}
			q := api.Request{Operation: operation, WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "archive"}
			if operation == "project.update" {
				p.Archived = true
				q.Value = encode(p)
			}
			if _, err := s.ProjectOperation(t.Context(), q); !errors.Is(err, failure) {
				t.Fatalf("lost stop failure: %v", err)
			}
			current, err := s.projectForRead(t.Context(), s.db, p.WorkspaceID, p.ID, true)
			if err != nil || !current.Archived {
				t.Fatalf("archive not durable: %#v %v", current, err)
			}
			failure = nil
			if _, err = s.ProjectOperation(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(stopped, []string{a.Conversation.ID, a.Conversation.ID}) {
				t.Fatalf("scope/retry: %v", stopped)
			}
			if err = s.AuthorizeExecution(t.Context(), other.WorkspaceID, "other-child"); err != nil {
				t.Fatalf("other parent fenced: %v", err)
			}
		})
	}
}

func TestConversationDeleteStopsSidecarsAndRetrySurvivesRestart(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	a := fixture("standalone")
	accepted, _, err := s.Accept(t.Context(), a, "accept")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("cancel deadline")
	if err = s.ConfigureSidecarLifecycle(t.Context(), func(context.Context, string, string) error { return failure }); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(t.Context(), a.Conversation.WorkspaceID, a.Conversation.ID); !errors.Is(err, failure) {
		t.Fatalf("stop failure: %v", err)
	}
	if err = s.AuthorizeExecution(t.Context(), a.Conversation.WorkspaceID, a.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted admission: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.root, s.owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	var stopped []string
	if err = reopened.ConfigureSidecarLifecycle(t.Context(), func(_ context.Context, _, id string) error { stopped = append(stopped, id); return nil }); err != nil {
		t.Fatal(err)
	}
	if err = reopened.Delete(t.Context(), a.Conversation.WorkspaceID, a.Conversation.ID); err != nil {
		t.Fatalf("delete retry: %v", err)
	}
	if !slices.Equal(stopped, []string{a.Conversation.ID, a.Conversation.ID}) {
		t.Fatalf("recovery: %v", stopped)
	}
	if err = reopened.Delete(t.Context(), "foreign", a.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}
}
