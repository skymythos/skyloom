package diagnosticexecution_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

type testBodies struct {
	mu      sync.Mutex
	values  map[string][]byte
	failPut bool
	onGet   func()
}

func (b *testBodies) Put(_ context.Context, key string, body []byte, _ string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failPut {
		return "", errors.New("object store offline")
	}
	b.values[key] = append([]byte(nil), body...)
	return diagnosticexecution.DigestBytes(body), nil
}
func (b *testBodies) Get(_ context.Context, key string, _ int64) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.onGet != nil {
		b.onGet()
	}
	value, ok := b.values[key]
	if !ok {
		return nil, diagnosticexecution.ErrNotFound
	}
	return append([]byte(nil), value...), nil
}
func (b *testBodies) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.values, key)
	return nil
}

func fixtureService(repository diagnosticexecution.Repository) (*diagnosticexecution.Service, *testBodies, sandboxdiagnostic.Request) {
	bodies := &testBodies{values: make(map[string][]byte)}
	request := sandboxdiagnostic.Request{UserID: "user", DelegationID: "diagnostic", ContextID: "context",
		Target: sandboxdiagnostic.Target{Kind: "task", ID: "task", WorkspaceID: "workspace", Generation: 2, ExecutionGeneration: 3},
		Origin: &sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: "turn", AudienceKind: "user", AudienceID: "user"}}
	return &diagnosticexecution.Service{Repository: repository, Bodies: bodies, Authorize: func(context.Context, diagnosticexecution.Scope) error { return nil }}, bodies, request
}

func fixtureArtifact(t *testing.T, request sandboxdiagnostic.Request, phase string) sandboxdiagnostic.ExecutionArtifact {
	t.Helper()
	identity, _ := json.Marshal(diagnosticexecution.ScopeOf(request))
	record := codemode.Record{Version: 1, ID: "0123456789abcdef0123456789abcdef", Identity: string(identity), State: "accepted", AcceptedAt: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC), RuntimeDigest: codemode.Digest("runtime"), SDKVersion: "1", Request: codemode.Request{Code: "export default async () => 42", Input: json.RawMessage(`{}`)}}
	if phase == "terminal" {
		record.State = "completed"
		record.Execution = &codemode.Result{Status: "completed", SourceCode: record.Request.Code, SourceDigest: codemode.Digest(record.Request.Code), Value: json.RawMessage(`42`)}
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	return sandboxdiagnostic.ExecutionArtifact{ExecutionID: record.ID, Phase: phase, Digest: diagnosticexecution.DigestBytes(raw), Body: raw}
}

func TestAcceptDurableRetryAndDigestConflict(t *testing.T) {
	service, bodies, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	artifact := fixtureArtifact(t, request, "accepted")
	bodies.failPut = true
	if _, err := service.Accept(t.Context(), request, artifact); err == nil {
		t.Fatal("object failure acknowledged")
	}
	receipts, err := service.List(t.Context(), diagnosticexecution.ScopeOf(request), "", 10)
	if err != nil || len(receipts) != 1 || receipts[0].Ready {
		t.Fatalf("pending receipt lost: %#v %v", receipts, err)
	}
	bodies.failPut = false
	receipt, err := service.Accept(t.Context(), request, artifact)
	if err != nil || receipt.Digest != artifact.Digest {
		t.Fatalf("retry: %#v %v", receipt, err)
	}
	if _, err = service.Accept(t.Context(), request, artifact); err != nil {
		t.Fatal(err)
	}
	conflict := artifact
	conflict.Body = append([]byte(" "), artifact.Body...)
	conflict.Digest = diagnosticexecution.DigestBytes(conflict.Body)
	if _, err = service.Accept(t.Context(), request, conflict); !errors.Is(err, diagnosticexecution.ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	if len(bodies.values) != 1 {
		t.Fatal("conflict wrote an orphan object")
	}
	_, raw, err := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "accepted")
	if err != nil || string(raw) != string(artifact.Body) {
		t.Fatalf("read: %v", err)
	}
}

func TestReadAndLearningRecheckRevocation(t *testing.T) {
	service, bodies, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	artifact := fixtureArtifact(t, request, "terminal")
	if _, err := service.Accept(t.Context(), request, fixtureArtifact(t, request, "accepted")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Accept(t.Context(), request, artifact); err != nil {
		t.Fatal(err)
	}
	leased, err := service.ClaimPending(t.Context(), "worker", time.Minute, 10)
	if err != nil || len(leased) != 1 {
		t.Fatalf("lease: %#v %v", leased, err)
	}
	allowed := true
	service.Authorize = func(context.Context, diagnosticexecution.Scope) error {
		if !allowed {
			return diagnosticexecution.ErrDenied
		}
		return nil
	}
	bodies.onGet = func() { allowed = false }
	if _, body, err := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "terminal"); !errors.Is(err, diagnosticexecution.ErrDenied) || body != nil {
		t.Fatalf("revoked body leaked: %v", err)
	}
	if err = service.CompleteLearning(t.Context(), leased[0].ID, leased[0].LeaseToken, "completed"); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("revoked completion: %v", err)
	}
	allowed = true
	if err = service.Revoke(t.Context(), diagnosticexecution.ScopeOf(request)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "terminal"); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("revoked receipt readable: %v", err)
	}
	if err = service.PurgeExpired(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if len(bodies.values) != 0 {
		t.Fatal("revoked private body retained")
	}
}

func TestLearningLeaseRecoveryRejectsOldToken(t *testing.T) {
	service, _, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	now := time.Now().UTC()
	service.Now = func() time.Time { return now }
	if _, err := service.Accept(t.Context(), request, fixtureArtifact(t, request, "accepted")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Accept(t.Context(), request, fixtureArtifact(t, request, "terminal")); err != nil {
		t.Fatal(err)
	}
	first, err := service.ClaimPending(t.Context(), "first", time.Second, 10)
	if err != nil || len(first) != 1 {
		t.Fatalf("first lease: %v", err)
	}
	now = now.Add(2 * time.Second)
	second, err := service.ClaimPending(t.Context(), "second", time.Second, 10)
	if err != nil || len(second) != 1 || second[0].LeaseToken == first[0].LeaseToken {
		t.Fatalf("recovery: %#v %v", second, err)
	}
	if err = service.CompleteLearning(t.Context(), first[0].ID, first[0].LeaseToken, "completed"); !errors.Is(err, diagnosticexecution.ErrLeaseLost) {
		t.Fatalf("old lease committed: %v", err)
	}
	if err = service.CompleteLearning(t.Context(), second[0].ID, second[0].LeaseToken, "completed"); err != nil {
		t.Fatal(err)
	}
}
