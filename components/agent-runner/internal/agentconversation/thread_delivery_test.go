package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

type capturingThreadWorkspace struct {
	threadWorkspaceStub
	changed bool
}

type failingCaptureWorkspace struct {
	threadWorkspaceStub
	err error
}

func (w *failingCaptureWorkspace) CaptureDelivery(context.Context, api.Thread) ([]api.ThreadRepository, error) {
	return nil, w.err
}

func (w *capturingThreadWorkspace) CaptureDelivery(_ context.Context, th api.Thread) ([]api.ThreadRepository, error) {
	repos := append([]api.ThreadRepository{}, th.Repositories...)
	for i := range repos {
		repos[i].BaseHead = repos[i].Head
		repos[i].ContentDigest = "content-digest"
		repos[i].DiffDigest = "diff-digest"
		repos[i].Changed = w.changed
	}
	return repos, nil
}
func completeThreadFixture(t *testing.T, s *Store, th api.Thread, id string) api.Thread {
	t.Helper()
	input := threadAcceptance(t, s, th, id)
	if th.WorkItemID != "" {
		input = managedThreadAcceptance(t, s, th, id)
	}
	a, _, err := s.Accept(t.Context(), input, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "实际交付内容"}); err != nil {
		t.Fatal(err)
	}
	th, err = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// 同代次后续交付使旧验收失效，capture重放必须返回持久化相同ID与摘要。
func TestThreadDeliveryCaptureReplayAndLatestReview(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	s.SetThreadWorkspace(&capturingThreadWorkspace{})
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "delivery", "repo"))
	th = completeThreadFixture(t, s, th, "first")
	d := th.Overview.LatestDelivery
	review := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "missing-snapshot", Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, Note: "人工核对", ExpectedRevision: th.Revision})}
	if _, err := s.ThreadOperation(t.Context(), review); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing snapshot=%v", err)
	}
	capture := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(map[string]string{"deliveryId": d.ID})}
	result, err := s.ThreadOperation(t.Context(), capture)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := result.(api.DeliveryRevision)
	replay, err := s.ThreadOperation(t.Context(), capture)
	if err != nil || replay.(api.DeliveryRevision).Digest != snapshot.Digest {
		t.Fatalf("capture replay=%+v %v", replay, err)
	}
	review.IdempotencyKey = "accept-snapshot"
	review.Value = encode(api.ThreadReview{DeliveryID: snapshot.ID, DeliveryDigest: snapshot.Digest, Status: api.ThreadReviewAccepted, Note: "人工核对", ExpectedRevision: th.Revision})
	if _, err = s.ThreadOperation(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	th, _ = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if th.Overview.BoardColumn != "done" {
		t.Fatalf("accepted=%+v", th.Overview)
	}
	th = completeThreadFixture(t, s, th, "second")
	if th.Overview.BoardColumn == "done" {
		t.Fatal("old acceptance applied to new delivery")
	}
	review.IdempotencyKey = "old-snapshot"
	review.Value = encode(api.ThreadReview{DeliveryID: snapshot.ID, DeliveryDigest: snapshot.Digest, Status: api.ThreadReviewAccepted, Note: "旧证据", ExpectedRevision: th.Revision})
	if _, err = s.ThreadOperation(t.Context(), review); !errors.Is(err, ErrConflict) {
		t.Fatalf("old accepted=%v", err)
	}
}

// 工作目录暂不可用或读取失败不能生成空快照；依赖恢复后同一交付可重试。
func TestThreadDeliveryCaptureDependencyFailureKeepsEvidencePending(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "capture-retry", "repo")), "first")
	d := th.Overview.LatestDelivery
	q := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(map[string]string{"deliveryId": d.ID})}

	s.SetThreadWorkspace(&threadWorkspaceStub{})
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing capturer: %v", err)
	}
	readErr := errors.New("workspace read failed")
	s.SetThreadWorkspace(&failingCaptureWorkspace{err: readErr})
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, readErr) {
		t.Fatalf("capture read failure: %v", err)
	}
	if _, err := threadDelivery(t.Context(), s.db, th, d.ID+"-snapshot"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed capture persisted snapshot: %v", err)
	}
	s.SetThreadWorkspace(&capturingThreadWorkspace{})
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil || result.(api.DeliveryRevision).ID != d.ID+"-snapshot" {
		t.Fatalf("capture retry: %+v %v", result, err)
	}
}

// 无仓库的交付没有文件快照义务，重复捕获应保持原始版本和摘要。
func TestThreadDeliveryCaptureWithoutRepositoryKeepsOriginalEvidence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "no-repository")), "first")
	d := th.Overview.LatestDelivery
	if len(d.MissingEvidence) != 0 {
		t.Fatalf("unexpected missing evidence: %+v", d.MissingEvidence)
	}
	q := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(map[string]string{"deliveryId": d.ID})}
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	got := result.(api.DeliveryRevision)
	if got.ID != d.ID || got.Digest != d.Digest {
		t.Fatalf("capture changed repository-free delivery: got=%+v want=%+v", got, d)
	}
}

// 同代次并行/先前必需执行失败不能被最后一轮成功掩盖。
func TestThreadOverviewKeepsEarlierRequiredFailure(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "aggregate"))
	a, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "failed"), "failed")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "failed", Text: "真实失败"}); err != nil {
		t.Fatal(err)
	}
	th = completeThreadFixture(t, s, th, "success")
	if th.Overview.BoardColumn != "blocked" || th.Overview.ExecutionState != "failed" {
		t.Fatalf("earlier failure hidden=%+v", th.Overview)
	}
}

type changingCaptureWorkspace struct {
	threadWorkspaceStub
	apply func(api.Thread)
}

func (w *changingCaptureWorkspace) CaptureDelivery(_ context.Context, th api.Thread) ([]api.ThreadRepository, error) {
	w.apply(th)
	return th.Repositories, nil
}

// 文件读取后出现新执行/新交付时，不能提交旧快照；这是受理与capture之间的真实竞争入口。
func TestThreadDeliveryCaptureRejectsConcurrentExecution(t *testing.T) {
	t.Parallel()
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "capture-race", "repo")), "first")
			d := th.Overview.LatestDelivery
			s.SetThreadWorkspace(&changingCaptureWorkspace{apply: func(current api.Thread) {
				if complete {
					completeThreadFixture(t, s, current, "new-delivery")
					return
				}
				if _, _, err := s.Accept(t.Context(), threadAcceptance(t, s, current, "new-active"), "new-active"); err != nil {
					t.Fatal(err)
				}
			}})
			q := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(map[string]string{"deliveryId": d.ID})}
			_, err := s.ThreadOperation(t.Context(), q)
			if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrActive) {
				t.Fatalf("concurrent capture accepted=%v", err)
			}
			if _, err = threadDelivery(t.Context(), s.db, th, d.ID+"-snapshot"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("stale snapshot persisted=%v", err)
			}
		})
	}
}

func TestThreadDeliveryReadOnlySummaryProgressAndOptionalAcceptNote(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "readonly-delivery"))
	a, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "first"), "first")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	text := "## Summary\n只读核查无误。\n\n## Details\n详细分析。"
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: text}); err != nil {
		t.Fatal(err)
	}
	th, err = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := th.Overview.LatestDelivery
	if d == nil || d.Summary != "只读核查无误。" || d.HasRepositoryChanges == nil || *d.HasRepositoryChanges || len(d.MissingEvidence) != 0 {
		t.Fatalf("readonly delivery=%+v", d)
	}
	if len(d.Verification) != 1 || d.Verification[0].Name != "execution" {
		t.Fatalf("unexpected verification on repo-less thread=%+v", d.Verification)
	}
	if th.Overview.Progress == nil || th.Overview.Progress.Summary != "只读核查无误。" {
		t.Fatalf("progress did not prefer delivery summary=%+v", th.Overview.Progress)
	}
	rejectEmpty := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "reject-empty", Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewRejected, Note: "   ", ExpectedRevision: th.Revision})}
	if _, err = s.ThreadOperation(t.Context(), rejectEmpty); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty reject note=%v", err)
	}
	acceptEmpty := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "accept-empty", Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, Note: "", ExpectedRevision: th.Revision})}
	reviewed, err := s.ThreadOperation(t.Context(), acceptEmpty)
	if err != nil || reviewed.(api.Thread).ReviewStatus != api.ThreadReviewAccepted {
		t.Fatalf("empty accept note failed=%+v %v", reviewed, err)
	}
}

func TestThreadDeliveryCaptureFiltersTestsNotRunWhenUnchanged(t *testing.T) {
	t.Parallel()
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%v", changed), func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			s.SetThreadWorkspace(&capturingThreadWorkspace{changed: changed})
			th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "repo-capture", "repo")), "work")
			d := th.Overview.LatestDelivery
			capture := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(map[string]string{"deliveryId": d.ID})}
			res, err := s.ThreadOperation(t.Context(), capture)
			if err != nil {
				t.Fatal(err)
			}
			snap := res.(api.DeliveryRevision)
			if snap.HasRepositoryChanges == nil || *snap.HasRepositoryChanges != changed || len(snap.MissingEvidence) != 0 {
				t.Fatalf("snapshot=%+v", snap)
			}
			hasTestsNotRun := false
			for _, v := range snap.Verification {
				if v.Name == "tests" && v.Status == "not_run" {
					hasTestsNotRun = true
				}
			}
			if hasTestsNotRun != changed {
				t.Fatalf("changed=%v hasTestsNotRun=%v verification=%+v", changed, hasTestsNotRun, snap.Verification)
			}
		})
	}
}

func TestAutoCaptureThreadDeliveryCapturesRepositorySnapshot(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	s.SetThreadWorkspace(&capturingThreadWorkspace{changed: false})
	th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "auto-capture", "repo")), "work")
	if len(th.Overview.LatestDelivery.MissingEvidence) != 1 || th.Overview.LatestDelivery.MissingEvidence[0] != "repository_snapshot" {
		t.Fatalf("expected missing snapshot=%+v", th.Overview.LatestDelivery)
	}
	server := &Server{store: s}
	server.autoCaptureThreadDelivery(t.Context(), native.RunRequest{WorkspaceID: th.WorkspaceID, ConversationID: th.ID})
	server.autoCaptureThreadDelivery(t.Context(), native.RunRequest{})
	updated, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	snap := updated.Overview.LatestDelivery
	if snap == nil || len(snap.MissingEvidence) != 0 || snap.HasRepositoryChanges == nil || *snap.HasRepositoryChanges {
		t.Fatalf("auto capture failed=%+v", snap)
	}
}

type blockingCaptureWorkspace struct {
	threadWorkspaceStub
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingCaptureWorkspace) CaptureDelivery(ctx context.Context, th api.Thread) ([]api.ThreadRepository, error) {
	w.once.Do(func() { close(w.started) })
	select {
	case <-w.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return (&capturingThreadWorkspace{changed: false}).CaptureDelivery(ctx, th)
}

func TestServerPendingCollaborationWaitsForAutoCaptureAndStreamFallback(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	ws := &blockingCaptureWorkspace{started: make(chan struct{}), release: make(chan struct{})}
	s.SetThreadWorkspace(ws)
	source := parentThreadSource(t, s, parent)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "sync-capture", "repo"))
	in := threadAcceptance(t, s, th, "work")
	in.ThreadSourceTurnID = source.ID
	accepted, _, err := s.Accept(t.Context(), in, "work")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNativeBatch(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID, []native.Event{
		{Sequence: 1, Kind: "message", Text: "前置说明。## Summary\n只读检查完成\n## Details\n全部细节"},
		{Sequence: 2, Kind: "completed", Text: ""},
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
		t.Fatal(err)
	}

	serverCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := &Server{store: s, generation: 7, ctx: serverCtx, cancel: cancel}
	release := server.beginAutoCapture()
	go func() {
		defer release()
		server.autoCaptureThreadDelivery(serverCtx, native.RunRequest{WorkspaceID: th.WorkspaceID, ConversationID: th.ID})
	}()
	<-ws.started

	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", s.owner, "x-fusion-runtime-generation", "7"))
	done := make(chan *api.Response, 1)
	go func() {
		resp, callErr := server.Call(ctx, &api.Request{Operation: "collaboration.pending"})
		if callErr != nil {
			t.Error(callErr)
			return
		}
		done <- resp
	}()
	select {
	case <-done:
		t.Fatal("collaboration.pending returned before autoCaptureThreadDelivery completed")
	case <-time.After(40 * time.Millisecond):
	}
	close(ws.release)
	resp := <-done
	var batches []api.CollaborationBatch
	if json.Unmarshal(resp.Data, &batches) != nil || len(batches) != 1 || batches[0].Receipts[0].Text != "只读检查完成" {
		t.Fatalf("unexpected batches=%s", resp.Data)
	}
	captured, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || len(captured.Overview.LatestDelivery.MissingEvidence) != 0 || captured.Overview.LatestDelivery.Summary != "只读检查完成" {
		t.Fatalf("delivery not captured before wakeup=%+v err=%v", captured.Overview.LatestDelivery, err)
	}
}
