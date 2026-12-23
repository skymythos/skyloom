package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func parentThreadSource(t *testing.T, store *Store, parent api.Conversation) api.Turn {
	t.Helper()
	request := fixture(parent.ID)
	request.Conversation, request.CreateConversation = parent, false
	accepted, _, err := store.Accept(t.Context(), request, "parent-source")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), parent.WorkspaceID, parent.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return accepted.Turn
}

func TestThreadReceiptTruncationPreservesUnicodeAndCorrectNavigation(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("x", 2999) + "完整结果" + strings.Repeat("长", 200)
	got := boundedReceiptText(text, "\n[完整结果请通过 project_thread_get 读取]")
	if !utf8.ValidString(got) || !strings.Contains(got, "project_thread_get") || strings.Contains(got, "role_agent_members") {
		t.Fatalf("thread truncated text=%q", got)
	}
	if got := receiptText(text); !strings.Contains(got, "role_agent_members/status") || !utf8.ValidString(got) {
		t.Fatalf("legacy truncation changed=%q", got)
	}
}

func TestThreadTerminalReceiptsAreDurableAndDoNotApprove(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"completed", "failed", "canceled", "interrupted", "input_required"} {
		t.Run(kind, func(t *testing.T) {
			store := openTest(t)
			project, parent, _ := threadFixture(t, store)
			source := parentThreadSource(t, store, parent)
			q := threadCreateRequest(project, parent, "child")
			q.TurnID = source.ID
			thread := createThreadFixture(t, store, q)
			if thread.SourceTurnID != source.ID {
				t.Fatalf("source not captured: %+v", thread)
			}
			input := threadAcceptance(t, store, thread, kind)
			input.ThreadSourceTurnID = source.ID
			accepted, _, err := store.Accept(t.Context(), input, kind)
			if err != nil || accepted.Turn.ThreadSourceTurnID != source.ID {
				t.Fatalf("admit source=%+v %v", accepted, err)
			}
			if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "canceled":
				_, _, err = store.Cancel(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, 2)
				if err == nil {
					var count int
					err = store.db.QueryRow(`SELECT count(*) FROM collaboration_receipts WHERE conversation=?`, parent.ID).Scan(&count)
					if err == nil && count != 0 {
						t.Fatalf("cancellation acknowledged before execution stopped: %d", count)
					}
				}
				if err == nil {
					stopped := accepted.Turn
					stopped.Status = "canceled"
					err = store.recordTurnStopped(t.Context(), stopped)
					if err == nil {
						err = store.recordTurnStopped(t.Context(), stopped)
					}
					if err == nil {
						var count int
						err = store.db.QueryRow(`SELECT count(*) FROM collaboration_receipts WHERE conversation=?`, parent.ID).Scan(&count)
						if err == nil && count != 1 {
							t.Fatalf("stopped replay produced duplicate receipt: %d", count)
						}
					}
				}
			case "interrupted":
				err = store.FailInterrupted(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID)
			default:
				event := native.Event{Sequence: 1, Kind: kind, Text: "真实执行结果", ErrorCode: "test_failure"}
				err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, event)
				if err == nil {
					err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, event)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			pending, err := store.PendingCollaboration(t.Context())
			if err != nil || len(pending) != 0 {
				t.Fatalf("resumed busy parent=%+v %v", pending, err)
			}
			if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "委派完成，等待结果"}); err != nil {
				t.Fatal(err)
			}
			pending, err = store.PendingCollaboration(t.Context())
			if err != nil || len(pending) != 1 || len(pending[0].Receipts) != 1 {
				t.Fatalf("receipt=%+v %v", pending, err)
			}
			receipt := pending[0].Receipts[0]
			if receipt.SourceTurnID != source.ID || receipt.ConversationID != parent.ID || receipt.SessionID != thread.ID || receipt.InvocationID != accepted.Turn.ID {
				t.Fatalf("wrong attribution=%+v", receipt)
			}
			status := "failed"
			if kind == "completed" {
				status = "ready"
			}
			if kind == "input_required" {
				status = "input_required"
			}
			if receipt.Status != status {
				t.Fatalf("status=%+v", receipt)
			}
			if kind == "completed" && receipt.Text != "真实执行结果" {
				t.Fatalf("fabricated result=%+v", receipt)
			}
			got, _ := store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
			if got.ReviewStatus != api.ThreadReviewPending {
				t.Fatalf("runtime approved=%+v", got)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(store.root, "owner")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reopened.Close() }()
			pendingAgain, err := reopened.PendingCollaboration(t.Context())
			if err != nil || len(pendingAgain) != 1 || pendingAgain[0].ID != pending[0].ID {
				t.Fatalf("outbox not durable=%+v %v", pendingAgain, err)
			}
		})
	}
}

func TestThreadSourceCannotBeForgedAndUserChatIsNotDelegation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "source-child"))
	input := threadAcceptance(t, store, thread, "forged")
	input.ThreadSourceTurnID = "missing"
	if _, _, err := store.Accept(t.Context(), input, "forged"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("forged source=%v", err)
	}
	other := fixture("other-conversation")
	other.Conversation.ProjectID = createProjectFixture(t, store, "other-source-project").ID
	if _, _, err := store.Accept(t.Context(), other, "other"); err != nil {
		t.Fatal(err)
	}
	input.ThreadSourceTurnID = other.Turn.ID
	if _, _, err := store.Accept(t.Context(), input, "cross-parent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross parent source=%v", err)
	}
	input.ThreadSourceTurnID = source.ID
	accepted, _, err := store.Accept(t.Context(), input, "legitimate")
	if err != nil {
		t.Fatal(err)
	}
	input.ThreadSourceTurnID = ""
	if _, _, err = store.Accept(t.Context(), input, "legitimate"); !errors.Is(err, ErrConflict) {
		t.Fatalf("source replay changed=%v", err)
	}
	if _, _, err = store.Cancel(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, 1); err != nil {
		t.Fatal(err)
	}
	user := threadAcceptance(t, store, thread, "user")
	user.Turn.ThreadSourceTurnID = source.ID
	a, _, err := store.Accept(t.Context(), user, "user")
	if err != nil || a.Turn.ThreadSourceTurnID != "" {
		t.Fatalf("user forged persisted source=%+v %v", a, err)
	}
	if _, _, err = store.Cancel(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, 1); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM collaboration_receipts WHERE conversation=?`, parent.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("user produced delegation=%d %v", count, err)
	}
}

func TestThreadReceiptsRespectParentStopAndContextBarrier(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"stop", "clean"} {
		t.Run(action, func(t *testing.T) {
			store := openTest(t)
			project, parent, _ := threadFixture(t, store)
			source := parentThreadSource(t, store, parent)
			thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "barrier"))
			input := threadAcceptance(t, store, thread, "result")
			input.ThreadSourceTurnID = source.ID
			a, _, err := store.Accept(t.Context(), input, "result")
			if err != nil {
				t.Fatal(err)
			}
			if action == "stop" {
				_, _, err = store.Cancel(t.Context(), parent.WorkspaceID, parent.ID, source.ID, 2)
			} else {
				err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "交接"})
				if err == nil {
					err = store.CleanContext(t.Context(), parent.WorkspaceID, parent.ID, "clean-main")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = store.Cancel(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, 1); err != nil {
				t.Fatal(err)
			}
			pending, err := store.PendingCollaboration(t.Context())
			if err != nil || len(pending) != 0 {
				t.Fatalf("barrier bypass=%+v %v", pending, err)
			}
		})
	}
}

func threadRPCContext(ctx context.Context, owner string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs("x-fusion-user-id", owner, "x-fusion-runtime-generation", "7"))
}

func TestThreadRPCWrappedConflictUsesCanonicalCode(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "wrapped"))
	workspace.cleanup = func(_ context.Context, current api.Thread, _ bool) (api.Thread, error) {
		return current, errors.Join(ErrConflict, fmt.Errorf("inspect private /internal/path: %w", ErrConflict))
	}
	server, err := NewServer(t.Context(), store, 7, &memberContextExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	request := cleanupRequest(thread, "wrapped-cleanup", false)
	response, err := server.Call(threadRPCContext(t.Context(), "owner"), &request)
	if err != nil || response.Error != "conflict" {
		t.Fatalf("noncanonical response=%+v %v", response, err)
	}
	for _, sentinel := range []error{ErrNotFound, ErrInvalid, ErrForbidden, ErrActive} {
		code, ok := conversationBusinessError(fmt.Errorf("private error: %w", sentinel))
		if !ok || code != sentinel.Error() {
			t.Fatalf("code=%q %v", code, ok)
		}
	}
	if _, ok := conversationBusinessError(errors.New("unknown private error")); ok {
		t.Fatal("unknown failure exposed as business error")
	}
}

func TestThreadRPCScopesAndNamedOperations(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	server, err := NewServer(context.Background(), store, 7, &memberContextExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	q := threadCreateRequest(project, parent, "rpc-thread")
	response, err := server.Call(threadRPCContext(t.Context(), "owner"), &q)
	if err != nil || response.Error != "" {
		t.Fatalf("RPC=%+v %v", response, err)
	}
	var thread api.Thread
	if err = json.Unmarshal(response.Data, &thread); err != nil || thread.ID != q.ConversationID {
		t.Fatalf("RPC thread=%+v %v", thread, err)
	}
	if _, err = server.Call(threadRPCContext(t.Context(), "other-owner"), &q); err == nil {
		t.Fatal("wrong owner accepted")
	}
	q.Operation, q.WorkspaceID = "project.thread.get", "other-workspace"
	response, err = server.Call(threadRPCContext(t.Context(), "owner"), &q)
	if err != nil || response.Error != ErrNotFound.Error() {
		t.Fatalf("workspace=%+v %v", response, err)
	}
}
