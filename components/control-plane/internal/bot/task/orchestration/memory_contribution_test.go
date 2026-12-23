package remotetask

import (
	"context"
	"errors"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
)

func TestMemoryContributionRelayDeliversTaskArtifactToMemoryStore(t *testing.T) {
	memoryService, memoryRepository, _, _, _ := memorytest.NativeService(t)
	bridge, _ := workflowmemory.New(memoryService)
	content := []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"Verified rollback.","candidates":[{"category":"expertise","title":"Rollback","content":"Verify rollback before release.","confidence":0.9}]}`)
	outbox := &memoryContributionOutboxFake{pending: []TaskMemoryContributionDelivery{{ID: "delivery-a", TaskID: "task-a", WorkspaceID: "workspace-a", UserID: "user-a", FlowID: "feature-delivery", ExecutionGeneration: 1, Artifacts: []TaskMemoryContributionArtifact{{WorkNodeID: "deliver", Attempt: 1, SHA256: "sha256:memory", Content: content}}}}}
	relay, err := NewMemoryContributionRelay(outbox, bridge, "worker-a", activeMemoryContributor)
	if err != nil {
		t.Fatal(err)
	}
	processed, err := relay.RunOnce(t.Context(), 10)
	if err != nil || processed != 1 || outbox.completed != "delivery-a" {
		t.Fatalf("processed = %d, completed = %q, error = %v", processed, outbox.completed, err)
	}
	if len(outbox.receipt.Results) != 1 || outbox.receipt.Results[0].Scope != "personal" || outbox.receipt.Results[0].ID == "" || outbox.receipt.Results[0].Title == "" {
		t.Fatalf("persisted receipt = %#v", outbox.receipt)
	}
	memories, err := memoryRepository.ListMemories(t.Context(), "user-a")
	if err != nil || len(memories) != 1 || !memories[0].Enabled {
		t.Fatalf("overview = %#v, error = %v", memories, err)
	}
}

func TestMemoryContributionRelayDoesNotClaimWhenDisabled(t *testing.T) {
	memoryService, _ := personalmemory.New(memorytest.New())
	bridge, _ := workflowmemory.New(memoryService)
	outbox := &memoryContributionOutboxFake{pending: []TaskMemoryContributionDelivery{{ID: "delivery-a"}}}
	relay, err := NewMemoryContributionRelay(outbox, bridge, "worker-a", activeMemoryContributor)
	if err != nil {
		t.Fatal(err)
	}
	relay.SetEnabled(func(context.Context) (bool, error) { return false, nil })
	processed, err := relay.RunOnce(t.Context(), 20)
	if err != nil || processed != 0 || len(outbox.pending) != 1 || outbox.completed != "" {
		t.Fatalf("processed=%d pending=%#v completed=%q err=%v", processed, outbox.pending, outbox.completed, err)
	}
}

type workflowCaptureFunc func(context.Context, workflowmemory.CaptureTaskContributionRequest) (workflowmemory.CaptureReceipt, error)

func (f workflowCaptureFunc) CaptureTaskContribution(ctx context.Context, request workflowmemory.CaptureTaskContributionRequest) (workflowmemory.CaptureReceipt, error) {
	return f(ctx, request)
}

func TestMemoryContributionRelayRetainsPartialResultsAcrossRetry(t *testing.T) {
	first := workflowmemory.ContributionResult{ID: "memory-a", Title: "第一条", Revision: 1, State: "confirmed", Scope: "personal"}
	second := workflowmemory.ContributionResult{ID: "memory-b", Title: "第二条", Revision: 1, State: "confirmed", Scope: "personal"}
	requests := 0
	bridge := workflowCaptureFunc(func(context.Context, workflowmemory.CaptureTaskContributionRequest) (workflowmemory.CaptureReceipt, error) {
		requests++
		if requests == 1 {
			return workflowmemory.CaptureReceipt{Results: []workflowmemory.ContributionResult{first}}, errors.New("later candidate unavailable")
		}
		return workflowmemory.CaptureReceipt{Results: []workflowmemory.ContributionResult{first, second}}, nil
	})
	delivery := TaskMemoryContributionDelivery{ID: "delivery-a", TaskID: "task-a", WorkspaceID: "workspace-a", UserID: "user-a", ExecutionGeneration: 1, Artifacts: []TaskMemoryContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:a", Content: []byte("valid")}}}
	outbox := &memoryContributionOutboxFake{pending: []TaskMemoryContributionDelivery{delivery}}
	relay, err := NewMemoryContributionRelay(outbox, bridge, "worker-a", activeMemoryContributor)
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := relay.RunOnce(t.Context(), 1); processed != 0 || err == nil || outbox.retried != delivery.ID || len(outbox.receipt.Results) != 1 {
		t.Fatalf("partial retry = processed:%d receipt:%#v error:%v", processed, outbox.receipt, err)
	}
	delivery.Receipt = outbox.receipt
	outbox.pending = []TaskMemoryContributionDelivery{delivery}
	if processed, err := relay.RunOnce(t.Context(), 1); processed != 1 || err != nil || len(outbox.receipt.Results) != 2 || outbox.receipt.Results[1] != second {
		t.Fatalf("completed retry = processed:%d receipt:%#v error:%v", processed, outbox.receipt, err)
	}
}

type memoryContributionOutboxFake struct {
	pending   []TaskMemoryContributionDelivery
	completed string
	retried   string
	dead      bool
	receipt   workflowmemory.CaptureReceipt
}

func (f *memoryContributionOutboxFake) ClaimTaskMemoryContributions(context.Context, string, uint, time.Duration, time.Time) ([]TaskMemoryContributionDelivery, error) {
	values := append([]TaskMemoryContributionDelivery(nil), f.pending...)
	f.pending = nil
	return values, nil
}
func (f *memoryContributionOutboxFake) CompleteTaskMemoryContribution(_ context.Context, id, _ string, _ time.Time) error {
	f.completed = id
	return nil
}
func (f *memoryContributionOutboxFake) CompleteTaskMemoryContributionWithReceipt(ctx context.Context, id, owner string, now time.Time, receipt workflowmemory.CaptureReceipt) error {
	f.receipt = receipt
	return f.CompleteTaskMemoryContribution(ctx, id, owner, now)
}
func (f *memoryContributionOutboxFake) RetryTaskMemoryContribution(_ context.Context, id, _ string, _ string, _ time.Time, dead bool) error {
	f.retried, f.dead = id, dead
	return nil
}
func (f *memoryContributionOutboxFake) RetryTaskMemoryContributionWithReceipt(ctx context.Context, id, owner, message string, availableAt time.Time, dead bool, receipt workflowmemory.CaptureReceipt) error {
	f.receipt = receipt
	return f.RetryTaskMemoryContribution(ctx, id, owner, message, availableAt, dead)
}

func activeMemoryContributor(_ context.Context, d TaskMemoryContributionDelivery) (identity.Principal, error) {
	return identity.Principal{SubjectID: d.UserID, Status: identity.UserActive, WorkspaceIDs: []string{d.WorkspaceID}}, nil
}
