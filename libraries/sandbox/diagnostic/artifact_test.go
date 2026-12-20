package sandboxdiagnostic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type artifactFixture struct {
	mu              sync.Mutex
	request         Request
	items           map[string]ExecutionArtifact
	acked           map[string]bool
	persisted       map[string]string
	authCalls       int
	reads           int
	acks            int
	accepts         int
	failAccept      bool
	wrongReceipt    bool
	failAck         bool
	lostAck         bool
	corrupt         bool
	revokeAfterRead bool
	revoked         bool
	ackSignal       chan string
}

func newArtifactFixture() *artifactFixture {
	r := testRequest()
	r.Origin = &Origin{ConversationID: "conversation-1", TurnID: "turn-1", AudienceKind: "user", AudienceID: r.UserID}
	return &artifactFixture{request: r, items: map[string]ExecutionArtifact{}, acked: map[string]bool{}, persisted: map[string]string{}, ackSignal: make(chan string, 8)}
}

func (f *artifactFixture) authorize(_ context.Context, request Request) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authCalls++
	return f.allowed(request)
}

func (f *artifactFixture) allowed(request Request) error {
	if f.revoked || request.UserID != f.request.UserID || request.Target != f.request.Target || request.ContextID != f.request.ContextID || request.DelegationID != f.request.DelegationID || request.Origin == nil || *request.Origin != *f.request.Origin {
		return errors.New("foreign diagnostic artifact")
	}
	return nil
}

func (f *artifactFixture) add(phase, text string) {
	body, _ := json.Marshal(map[string]string{"id": "execution-1", "state": phase, "sourceCode": text})
	digest := sha256.Sum256(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[phase] = ExecutionArtifact{ExecutionID: "execution-1", Phase: phase, Digest: hex.EncodeToString(digest[:]), Body: body}
}

func artifactReference(item ExecutionArtifact) ArtifactRef {
	return ArtifactRef{ExecutionID: item.ExecutionID, Phase: item.Phase, Digest: item.Digest, Size: len(item.Body)}
}

func (f *artifactFixture) List(_ context.Context, request Request, _ string) (ArtifactPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.allowed(request); err != nil {
		return ArtifactPage{}, err
	}
	page := ArtifactPage{}
	for _, phase := range []string{"accepted", "terminal"} {
		if item, ok := f.items[phase]; ok && !f.acked[phase] {
			page.Artifacts = append(page.Artifacts, artifactReference(item))
		}
	}
	return page, nil
}

func (f *artifactFixture) Read(_ context.Context, request Request, ref ArtifactRef, offset, limit int) (ArtifactChunk, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.allowed(request); err != nil {
		return ArtifactChunk{}, err
	}
	item := f.items[ref.Phase]
	if ref != artifactReference(item) {
		return ArtifactChunk{}, errors.New("wrong artifact reference")
	}
	end := min(len(item.Body), offset+limit)
	data := append([]byte(nil), item.Body[offset:end]...)
	if f.corrupt {
		data[0] ^= 1
	}
	f.reads++
	if f.revokeAfterRead {
		f.revoked = true
	}
	return ArtifactChunk{ArtifactRef: ref, Offset: offset, Data: data, EOF: end == len(item.Body)}, nil
}

func (f *artifactFixture) Acknowledge(_ context.Context, request Request, ref ArtifactRef, receipt Receipt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.allowed(request); err != nil {
		return err
	}
	if receipt.Digest != ref.Digest || f.persisted[ref.Phase] != ref.Digest || ref != artifactReference(f.items[ref.Phase]) {
		return errors.New("artifact was not durably accepted")
	}
	if f.failAck {
		return errors.New("ack store unavailable")
	}
	f.acked[ref.Phase] = true
	f.acks++
	f.ackSignal <- ref.Phase
	if f.lostAck {
		return errors.New("ack response lost")
	}
	return nil
}

func (f *artifactFixture) Accept(ctx context.Context, request Request, item ExecutionArtifact) (Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err := f.allowed(request); err != nil {
		return Receipt{}, err
	}
	f.accepts++
	if f.failAccept {
		return Receipt{}, errors.New("database unavailable with protected content")
	}
	if f.wrongReceipt {
		return Receipt{Digest: "wrong"}, nil
	}
	if digest := f.persisted[item.Phase]; digest != "" && digest != item.Digest {
		return Receipt{}, errors.New("digest conflict")
	}
	f.persisted[item.Phase] = item.Digest
	return Receipt{Digest: item.Digest}, nil
}

func artifactTestClient(t *testing.T, f *artifactFixture, executor Executor) (*Client, string) {
	t.Helper()
	server := httptest.NewTLSServer(NewHandlerWithArtifacts(executor, f.authorize, f))
	t.Cleanup(server.Close)
	return (&Client{HTTP: server.Client()}).WithCollector(f), server.URL
}

func TestArtifactCollectionRunsDuringSynchronousDiagnosis(t *testing.T) {
	f := newArtifactFixture()
	var executions atomic.Int32
	client, endpoint := artifactTestClient(t, f, ExecutorFunc(func(ctx context.Context, _ Request) (Report, error) {
		executions.Add(1)
		for _, phase := range []string{"accepted", "terminal"} {
			f.add(phase, strings.Repeat("实际源码证据", 20000))
			select {
			case got := <-f.ackSignal:
				if got != phase {
					return Report{}, errors.New("wrong ACK phase")
				}
			case <-ctx.Done():
				return Report{}, ctx.Err()
			}
		}
		return Report{Text: "durable evidence available"}, nil
	}))
	report, err := client.Diagnose(t.Context(), endpoint, f.request)
	if err != nil || report.Status != "completed" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if executions.Load() != 1 || f.accepts != 2 || f.acks != 2 || f.reads < 4 || len(f.persisted) != 2 {
		t.Fatalf("executions=%d accepts=%d acks=%d reads=%d", executions.Load(), f.accepts, f.acks, f.reads)
	}
	if err := client.Collect(t.Context(), endpoint, f.request); err != nil || executions.Load() != 1 || f.accepts != 2 {
		t.Fatalf("retry re-executed or recollected: %v", err)
	}
}

func TestArtifactCancellationCollectsDelayedTerminalWithoutReexecution(t *testing.T) {
	f := newArtifactFixture()
	started := make(chan struct{})
	var executions atomic.Int32
	client, endpoint := artifactTestClient(t, f, ExecutorFunc(func(ctx context.Context, _ Request) (Report, error) {
		executions.Add(1)
		f.add("accepted", "actual source")
		select {
		case <-f.ackSignal:
			close(started)
		case <-ctx.Done():
			return Report{}, ctx.Err()
		}
		<-ctx.Done()
		// 终态落盘晚于 HTTP 取消返回，首个空列表不能使客户端提前结束收尾。
		timer := time.NewTimer(200 * time.Millisecond)
		defer timer.Stop()
		<-timer.C
		f.add("terminal", "canceled execution evidence")
		select {
		case <-f.ackSignal:
		case <-t.Context().Done():
		}
		return Report{}, ctx.Err()
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.Diagnose(ctx, endpoint, f.request)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("accepted record was not acknowledged during SendMessage")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if executions.Load() != 1 || !f.acked["terminal"] || len(f.persisted) != 2 {
		t.Fatalf("executions=%d acked=%v persisted=%v", executions.Load(), f.acked, f.persisted)
	}
}

func TestArtifactPersistenceFailurePreventsCodeExecution(t *testing.T) {
	f := newArtifactFixture()
	f.failAccept = true
	var codeExecutions atomic.Int32
	client, endpoint := artifactTestClient(t, f, ExecutorFunc(func(ctx context.Context, _ Request) (Report, error) {
		f.add("accepted", "unacknowledged source")
		select {
		case <-f.ackSignal:
			codeExecutions.Add(1)
			return Report{Text: "must not execute"}, nil
		case <-ctx.Done():
			return Report{}, ctx.Err()
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := client.Diagnose(ctx, endpoint, f.request)
	if err == nil || strings.Contains(err.Error(), "protected content") || codeExecutions.Load() != 0 {
		t.Fatalf("code executions=%d err=%v", codeExecutions.Load(), err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.acks != 0 || f.accepts < 3 || len(f.persisted) != 0 || len(f.items) != 1 {
		t.Fatalf("acks=%d accepts=%d persisted=%v items=%v", f.acks, f.accepts, f.persisted, f.items)
	}
}

func TestArtifactFailureKeepsOutboxForRetry(t *testing.T) {
	for _, scenario := range []string{"persistence", "wrong receipt", "corrupt body", "revocation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newArtifactFixture()
			f.add("terminal", "actual source")
			client, endpoint := artifactTestClient(t, f, nil)
			switch scenario {
			case "persistence":
				f.failAccept = true
			case "wrong receipt":
				f.wrongReceipt = true
			case "corrupt body":
				f.corrupt = true
			case "revocation":
				f.revokeAfterRead = true
			}
			if err := client.Collect(t.Context(), endpoint, f.request); err == nil || strings.Contains(err.Error(), "protected content") {
				t.Fatalf("unsafe collection failure=%v", err)
			}
			if f.acks != 0 || f.acked["terminal"] {
				t.Fatal("failed collection was acknowledged")
			}
			f.failAccept, f.wrongReceipt, f.corrupt, f.revokeAfterRead, f.revoked = false, false, false, false, false
			if err := client.Collect(t.Context(), endpoint, f.request); err != nil || f.acks != 1 {
				t.Fatalf("retry acks=%d err=%v", f.acks, err)
			}
		})
	}
}

func TestArtifactOperationsReauthorizeScopeAndBoundReads(t *testing.T) {
	f := newArtifactFixture()
	f.add("terminal", "source")
	client, endpoint := artifactTestClient(t, f, nil)
	request := artifactScope(f.request)
	ref := artifactReference(f.items["terminal"])
	var chunk ArtifactChunk
	for _, scenario := range []string{"user", "workspace", "generation", "origin", "offset", "limit", "digest"} {
		t.Run(scenario, func(t *testing.T) {
			bad := request
			origin := *request.Origin
			bad.Origin = &origin
			params := artifactParams{Request: bad, Artifact: ref, Limit: MaxArtifactChunkBytes}
			switch scenario {
			case "user":
				params.Request.UserID = "user-other"
			case "workspace":
				params.Request.Target.WorkspaceID = "workspace-other"
			case "generation":
				params.Request.Target.Generation++
			case "origin":
				params.Request.Origin.TurnID = "turn-other"
			case "offset":
				params.Offset = -1
			case "limit":
				params.Limit = MaxArtifactChunkBytes + 1
			case "digest":
				params.Artifact.Digest = strings.Repeat("0", 64)
			}
			if err := client.artifactCall(t.Context(), endpoint, params.Request, artifactReadMethod, params, &chunk); err == nil {
				t.Fatal("invalid artifact read accepted")
			}
		})
	}
	if err := client.Collect(t.Context(), endpoint, f.request); err != nil || f.acks != 1 {
		t.Fatalf("valid collection failed: %v", err)
	}
}

func TestArtifactAcknowledgementRetryDoesNotReexecute(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "before acknowledgement", true: "after acknowledgement"}[lost], func(t *testing.T) {
			f := newArtifactFixture()
			f.add("terminal", "original execution evidence")
			f.failAck, f.lostAck = !lost, lost
			client, endpoint := artifactTestClient(t, f, ExecutorFunc(func(context.Context, Request) (Report, error) {
				t.Error("collection retry executed diagnostic code")
				return Report{}, nil
			}))
			if err := client.Collect(t.Context(), endpoint, f.request); err == nil {
				t.Fatal("acknowledgement failure was hidden")
			}
			if len(f.persisted) != 1 {
				t.Fatal("persisted evidence was lost with acknowledgement response")
			}
			f.failAck, f.lostAck = false, false
			if err := client.Collect(t.Context(), endpoint, f.request); err != nil || f.acks != 1 {
				t.Fatalf("retry acks=%d err=%v", f.acks, err)
			}
			wantAccepts := 2
			if lost {
				wantAccepts = 1
			}
			if f.accepts != wantAccepts {
				t.Fatalf("accepts=%d want=%d", f.accepts, wantAccepts)
			}
		})
	}
}

func TestArtifactCollectionStripsModelAndQuerySecrets(t *testing.T) {
	f := newArtifactFixture()
	f.add("accepted", "source")
	f.request.Model = &Model{APIKey: "model-secret"}
	f.request.Queries = &QueryBridge{URL: "https://example.invalid", Headers: map[string]string{"Authorization": "query-secret"}}
	client, endpoint := artifactTestClient(t, f, nil)
	if err := client.Collect(t.Context(), endpoint, f.request); err != nil {
		t.Fatal(err)
	}
	if f.authCalls < 3 {
		t.Fatalf("each operation must authorize: %d", f.authCalls)
	}
}
