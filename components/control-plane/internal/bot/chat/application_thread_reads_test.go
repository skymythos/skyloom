package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type threadReadRepository struct {
	*chattest.MemoryRepository
	threadID, parentID string
}

func (r threadReadRepository) GetConversation(ctx context.Context, owner, workspace, conversation string) (workspaceagent.ConversationDetail, error) {
	detail, err := r.MemoryRepository.GetConversation(ctx, owner, workspace, conversation)
	if err == nil {
		detail.Conversation.ThreadID = r.threadID
		detail.Conversation.ParentConversationID = r.parentID
	}
	return detail, err
}

type threadReadWorkspace struct {
	fakeConversationWorkspace
	prepareError error
}

func (w *threadReadWorkspace) Prepare(ctx context.Context, principal identity.Principal, workspace, conversation string) (conversationworkspace.Binding, error) {
	binding, _ := w.fakeConversationWorkspace.Prepare(ctx, principal, workspace, conversation)
	return binding, w.prepareError
}

func TestApplicationReadOnlyThreadDoesNotPrepareWorkspace(t *testing.T) {
	for _, test := range []struct {
		name, threadID, parentID string
		prepareError, wantError  error
		wantPrepares             int
	}{
		{name: "registered thread", threadID: "thread-a", parentID: "main-a", prepareError: conversationworkspace.ErrConflict},
		{name: "ordinary conversation", wantPrepares: 5},
		{name: "ordinary fork", parentID: "main-a", wantPrepares: 5},
		{name: "prepare failure", prepareError: conversationworkspace.ErrConflict, wantError: conversationworkspace.ErrConflict, wantPrepares: 5},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := threadReadRepository{MemoryRepository: chattest.NewMemoryRepository(), threadID: test.threadID, parentID: test.parentID}
			service, _ := workspaceagent.New(repository)
			contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
			application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{})
			workspace := &threadReadWorkspace{prepareError: test.prepareError}
			owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			accepted, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "inspect", IdempotencyKey: "thread-read"})
			if err != nil {
				t.Fatal(err)
			}
			// Legacy generation-zero sessions still exercise read-only workspace behavior.
			if err := application.SetConversationWorkspace(workspace); err != nil {
				t.Fatal(err)
			}
			exerciseConversationReads(t, application, owner, accepted.Conversation.ID, test.wantError)
			if workspace.prepareCalls != test.wantPrepares {
				t.Fatalf("prepare calls %d, want %d", workspace.prepareCalls, test.wantPrepares)
			}
			foreign := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace-a"}}
			exerciseConversationReads(t, application, foreign, accepted.Conversation.ID, workspaceagent.ErrNotFound)
			if workspace.prepareCalls != test.wantPrepares {
				t.Fatal("foreign reads reached workspace preparation")
			}
		})
	}
}

func exerciseConversationReads(t *testing.T, application *workspaceagent.Application, principal identity.Principal, conversation string, want error) {
	t.Helper()
	for name, read := range map[string]func() error{
		"files": func() error {
			_, err := application.ListConversationFiles(t.Context(), principal, "workspace-a", conversation, conversationworkspace.ScopeInputs)
			return err
		},
		"file": func() error {
			_, err := application.ReadConversationFile(t.Context(), principal, "workspace-a", conversation, conversationworkspace.ScopeInputs, "brief.md", 0, 1024)
			return err
		},
		"repositories": func() error {
			_, err := application.ListConversationRepositories(t.Context(), principal, "workspace-a", conversation)
			return err
		},
		"changes": func() error {
			_, err := application.ConversationRepositoryChanges(t.Context(), principal, "workspace-a", conversation, "repo")
			return err
		},
		"diff": func() error {
			_, err := application.ConversationRepositoryDiff(t.Context(), principal, "workspace-a", conversation, "repo", "hello.txt")
			return err
		},
	} {
		if err := read(); !errors.Is(err, want) {
			t.Fatalf("%s error %v, want %v", name, err, want)
		}
	}
}
