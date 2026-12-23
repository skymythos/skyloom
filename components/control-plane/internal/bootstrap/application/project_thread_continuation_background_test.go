package application

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type continuationOwnerFixture struct{ user string }

func (f continuationOwnerFixture) ListPersonalEnvironments(context.Context) ([]development.PersonalEnvironment, error) {
	return []development.PersonalEnvironment{{UserID: f.user, DesiredState: development.DesiredRunning}}, nil
}

type nativeContinuationFault struct {
	*workspaceagent.Application
	mode     string
	attempts atomic.Int32
	mu       sync.Mutex
	keys     []string
	batches  []string
}

func (f *nativeContinuationFault) SubmitCollaborationBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch, key string) (workspaceagent.Acceptance, error) {
	attempt := f.attempts.Add(1)
	f.mu.Lock()
	f.keys, f.batches = append(f.keys, key), append(f.batches, batch.ID)
	f.mu.Unlock()
	if f.mode == "cancel-unaccepted" || f.mode == "retry-unaccepted" && attempt == 1 {
		return workspaceagent.Acceptance{}, context.DeadlineExceeded
	}
	accepted, err := f.Application.SubmitCollaborationBatch(ctx, p, batch, key)
	if err == nil && f.mode == "accepted-response-lost" && attempt == 1 {
		return workspaceagent.Acceptance{}, context.DeadlineExceeded
	}
	return accepted, err
}

func (f *nativeContinuationFault) assertStableIdentity(t *testing.T, activation collaborationrun.CoordinatorActivation) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, key := range f.keys {
		if key != activation.InvocationID || f.batches[i] != activation.ContinuationID || activation.Target.Generation != 7 {
			t.Fatalf("retry changed registered identity: key=%s batch=%s activation=%+v", key, f.batches[i], activation)
		}
	}
	if f.mode == "retry-unaccepted" && len(f.keys) < 2 || f.mode == "accepted-response-lost" && len(f.keys) != 1 {
		t.Fatalf("unexpected submit count for %s: %d", f.mode, len(f.keys))
	}
}

// 真实 HTTP/PG/Runner 产生 Thread 回执；启动生产后台扫描，而非在测试里直接续接主会话。
func TestProjectThreadBackgroundContinuesMainAfterDelivery(t *testing.T) {
	testProjectThreadBackgroundContinuation(t, "normal")
}

// 未受理续轮的超时不能变成已执行，但用户取消必须最终关闭这条持久义务。
func TestProjectThreadBackgroundCancellationClosesUnacceptedContinuation(t *testing.T) {
	testProjectThreadBackgroundContinuation(t, "cancel-unaccepted")
}

func TestProjectThreadBackgroundRetriesUnacceptedContinuation(t *testing.T) {
	testProjectThreadBackgroundContinuation(t, "retry-unaccepted")
}

func TestProjectThreadBackgroundReconcilesAcceptedLostResponse(t *testing.T) {
	testProjectThreadBackgroundContinuation(t, "accepted-response-lost")
}

func startNativeContinuationBackground(t *testing.T, a *roleAutoRuntime, w *dispatchRunnerWire) {
	t.Helper()
	var err error
	a.reconciler, err = collaborationrun.NewReconciler(collaborationrun.ReconcilerConfig{Repository: a.repo, Control: a.control, Submitter: a, Checker: a.authority, Publisher: a, Owner: "background-continuation-test", LeaseTTL: time.Second, PollInterval: time.Second, AuthorityInterval: time.Minute, BatchSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	for _, run := range []func(){func() { a.Run(ctx) }, func() {
		runCollaborationContinuations(ctx, continuationOwnerFixture{w.runner.owner.SubjectID}, w.runner.identities, w.runner.app)
	}, func() { runProjectThreadDispatches(ctx, w.runner.app) }} {
		workers.Go(run)
	}
	t.Cleanup(func() { stop(); workers.Wait() })
}

func testProjectThreadBackgroundContinuation(t *testing.T, mode string) {
	w := newDispatchRunnerWire(t)
	a := newProjectDispatchRealReclamation(t, w.runner).runtime
	fault := &nativeContinuationFault{Application: w.runner.app, mode: mode}
	if mode != "normal" {
		a.conversations = fault
	}
	startNativeContinuationBackground(t, a, w)
	var operation workspaceagent.ProjectThreadDispatchOperation
	w.call(http.MethodPost, "project-thread-dispatch", w.request("background-delivery"), http.StatusOK, &operation)
	deadline, cancellationSent := time.Now().Add(14*time.Second), false
	for time.Now().Before(deadline) {
		if mode == "cancel-unaccepted" {
			// 取消以真实提交尝试和PG终态为证据；无关的会话轮询会争用Runner存储。
			if fault.attempts.Load() > 0 && cancelPendingNativeContinuation(t, a, w, &cancellationSent) {
				return
			}
		} else {
			var detail workspaceagent.ConversationDetail
			w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+w.parent.ID, nil, http.StatusOK, &detail)
			if nativeContinuationCompleted(t, a, w, fault, detail) {
				return
			}
		}
		poll := time.NewTimer(25 * time.Millisecond)
		<-poll.C
	}
	runs, _ := a.ListRuns(t.Context(), w.runner.owner, "workspace", w.parent.ID)
	t.Fatalf("background continuation did not converge: mode=%s attempts=%d runs=%+v", mode, fault.attempts.Load(), runs)
}

func nativeContinuationCompleted(t *testing.T, a *roleAutoRuntime, w *dispatchRunnerWire, fault *nativeContinuationFault, detail workspaceagent.ConversationDetail) bool {
	t.Helper()
	if len(detail.Turns) < 2 || detail.Turns[len(detail.Turns)-1].Status != workspaceagent.TurnSucceeded {
		return false
	}
	runs, err := a.ListRuns(t.Context(), w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(runs) != 1 || len(detail.Turns) != 2 {
		t.Fatalf("continuation changed root or duplicated execution: turns=%d roots=%+v error=%v", len(detail.Turns), runs, err)
	}
	activation, err := a.repo.Coordinator(t.Context(), runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := a.repo.GetContinuation(t.Context(), activation.ContinuationID)
	if err != nil || continuation.State != collaborationrun.ContinuationSubmitted {
		return false
	}
	fault.assertStableIdentity(t, activation)
	return true
}

func cancelPendingNativeContinuation(t *testing.T, a *roleAutoRuntime, w *dispatchRunnerWire, sent *bool) bool {
	t.Helper()
	runs, err := a.ListRuns(t.Context(), w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("registered root unavailable: %+v %v", runs, err)
	}
	if !*sent {
		if err := a.ControlRun(t.Context(), w.runner.owner, roleimhttp.RunControl{WorkspaceID: "workspace", ConversationID: w.parent.ID, RootID: runs[0].ID, Revision: runs[0].Revision, Action: "cancel"}); err != nil {
			t.Fatal(err)
		}
		*sent = true
	}
	return runs[0].State == collaborationrun.RootCancelled && runs[0].ActiveCount == 0
}
