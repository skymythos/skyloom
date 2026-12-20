package application

import (
	"context"
	"errors"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 常规回执扫描应按同一持久身份恢复未受理意图，不因预先登记的 Turn 尚不存在而永久挡住重试。
func TestNativeThreadPendingScanRetriesUnacceptedContinuation(t *testing.T) {
	t.Parallel()
	a, chat, p, _, batch := newThreadMainFixture(t)
	fault := &nativeAdmissionFault{threadMainCatalog: chat, findErrorAt: 1}
	a.conversations = fault
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, context.DeadlineExceeded) || chat.starts != 0 {
		t.Fatalf("initial unaccepted interruption: starts=%d error=%v", chat.starts, err)
	}
	fault.findErrorAt = 0
	if handled, err := a.HandleBatch(t.Context(), p, batch); err != nil || !handled || chat.starts != 1 {
		t.Fatalf("stable pending work did not recover: handled=%v starts=%d error=%v", handled, chat.starts, err)
	}
}

func TestNativeThreadPendingScanConfirmsAcceptedLostResponse(t *testing.T) {
	t.Parallel()
	a, chat, p, _, batch := newThreadMainFixture(t)
	a.conversations = &nativeAdmissionFault{threadMainCatalog: chat, acceptThenFail: true}
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, context.DeadlineExceeded) || chat.starts != 1 {
		t.Fatalf("accepted response was not lost: starts=%d error=%v", chat.starts, err)
	}
	if err := a.reconcileNativeRoots(t.Context()); err != nil {
		t.Fatal(err)
	}
	continuation, err := a.repo.GetContinuation(t.Context(), batch.ID)
	if err != nil || continuation.State != collaborationrun.ContinuationSubmitted || chat.starts != 1 {
		t.Fatalf("observed accepted execution was not confirmed: %+v starts=%d error=%v", continuation, chat.starts, err)
	}
}

// 每个负例都从真实登记后尚未受理的 PG 账本开始，避免把不存在 Turn 当作可重试证明。
func pendingNativeRetryFixture(t *testing.T) (*roleAutoRuntime, *threadMainCatalog, identity.Principal, collaborationrun.Root, collaborationrun.CoordinatorActivation) {
	t.Helper()
	a, chat, p, root, batch := newThreadMainFixture(t)
	a.conversations = &nativeAdmissionFault{threadMainCatalog: chat, findErrorAt: 1}
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, context.DeadlineExceeded) || chat.starts != 0 {
		t.Fatalf("prepare pending admission: starts=%d error=%v", chat.starts, err)
	}
	parent, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.conversations = chat
	return a, chat, p, root, parent
}

func assertNativeContinuationPreserved(t *testing.T, a *roleAutoRuntime, chat *threadMainCatalog, rootID, continuationID string) func() {
	t.Helper()
	root, err := a.repo.GetRoot(t.Context(), rootID)
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := a.repo.GetContinuation(t.Context(), continuationID)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := a.repo.Coordinator(t.Context(), rootID)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		gotRoot, rootErr := a.repo.GetRoot(t.Context(), rootID)
		gotContinuation, continuationErr := a.repo.GetContinuation(t.Context(), continuationID)
		gotParent, parentErr := a.repo.Coordinator(t.Context(), rootID)
		if rootErr != nil || continuationErr != nil || parentErr != nil {
			t.Fatalf("read retained obligation: %v %v %v", rootErr, continuationErr, parentErr)
		}
		if !reflect.DeepEqual(root, gotRoot) || !reflect.DeepEqual(continuation, gotContinuation) || !reflect.DeepEqual(parent, gotParent) || chat.starts != 0 {
			t.Fatalf("refused admission changed durable obligation: root=%+v continuation=%+v parent=%+v starts=%d", gotRoot, gotContinuation, gotParent, chat.starts)
		}
	}
}

func TestNativeThreadPendingRetryRejectsUnprovenAuthority(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"missing-continuation", "missing-turn", "unknown-continuation", "foreign-root", "already-submitted", "paused-root", "acceptance-unknown"} {
		t.Run(scenario, func(t *testing.T) {
			a, chat, _, root, parent := pendingNativeRetryFixture(t)
			rootID, continuationID := root.ID, parent.ContinuationID
			want := collaborationrun.ErrExecutionUnverifiable
			switch scenario {
			case "missing-continuation":
				parent.ContinuationID = ""
			case "missing-turn":
				parent.NativeTurnID = ""
			case "unknown-continuation":
				parent.ContinuationID, want = "unregistered-batch", collaborationrun.ErrNotFound
			case "foreign-root":
				root.ID = "foreign-root"
			case "already-submitted":
				continuation, err := a.repo.GetContinuation(t.Context(), continuationID)
				if err != nil {
					t.Fatal(err)
				}
				if err = a.repo.ConfirmContinuation(t.Context(), continuationID, continuation.Fence, parent.InvocationID); err != nil {
					t.Fatal(err)
				}
			case "paused-root":
				pausePendingNativeRoot(t, a, rootID)
				want = collaborationrun.ErrRootNotActive
			case "acceptance-unknown":
				a.conversations = &nativeAdmissionFault{threadMainCatalog: chat, findErrorAt: 1}
				want = context.DeadlineExceeded
			}
			unchanged := assertNativeContinuationPreserved(t, a, chat, rootID, continuationID)
			if err := a.recoverUnacceptedNativeCoordinator(t.Context(), root, parent); !errors.Is(err, want) {
				t.Fatalf("refusal=%v want=%v", err, want)
			}
			unchanged()
		})
	}
}

func pausePendingNativeRoot(t *testing.T, a *roleAutoRuntime, rootID string) {
	t.Helper()
	root, err := a.repo.GetRoot(t.Context(), rootID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.repo.SetPaused(t.Context(), rootID, root.OwnerUserID, root.Revision, true); err != nil {
		t.Fatal(err)
	}
}

func TestNativeThreadObservedAcceptanceRejectsUnknownOrForeignIdentity(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"unknown-continuation", "foreign-root", "paused-root", "acceptance-unknown", "turn", "conversation", "workspace", "owner"} {
		t.Run(scenario, func(t *testing.T) {
			a, chat, p, root, parent := pendingNativeRetryFixture(t)
			rootID, continuationID := root.ID, parent.ContinuationID
			accepted := workspaceagent.Acceptance{Conversation: chat.parent.Conversation, Turn: workspaceagent.Turn{ID: parent.NativeTurnID}}
			var source nativeMainConversations = chat
			want := collaborationrun.ErrExecutionUnverifiable
			switch scenario {
			case "unknown-continuation":
				parent.ContinuationID, want = "unregistered-batch", collaborationrun.ErrNotFound
			case "foreign-root":
				root.ID = "foreign-root"
			case "paused-root":
				pausePendingNativeRoot(t, a, rootID)
				want = collaborationrun.ErrRootNotActive
			case "acceptance-unknown":
				source = &nativeAdmissionFault{threadMainCatalog: chat, findErrorAt: 1}
				want = context.DeadlineExceeded
			case "turn":
				accepted.Turn.ID = "foreign-turn"
			case "conversation":
				accepted.Conversation.ID = "foreign-conversation"
			case "workspace":
				accepted.Conversation.WorkspaceID = "foreign-workspace"
			case "owner":
				accepted.Conversation.UserID = "foreign-owner"
			}
			chat.accepted[parent.InvocationID] = accepted
			unchanged := assertNativeContinuationPreserved(t, a, chat, rootID, continuationID)
			if err := a.confirmObservedNativeContinuation(t.Context(), p, root, parent, source); !errors.Is(err, want) {
				t.Fatalf("acceptance refusal=%v want=%v", err, want)
			}
			unchanged()
		})
	}
}
