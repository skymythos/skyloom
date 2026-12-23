package tasksource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
)

type summaryBackend struct {
	*taskBackend
	revision          string
	changedDuringRead bool
	missing           bool
	executionReads    int
}

type batchSummaryBackend struct {
	*summaryBackend
	calls, ids int
	fail       error
}

func (b *batchSummaryBackend) InteractionTaskGenerations(_ context.Context, user, workspace string, ids []string) (map[string]uint64, error) {
	if user != "actor" || workspace != "workspace" {
		return nil, interaction.ErrForbidden
	}
	b.calls++
	b.ids += len(ids)
	return map[string]uint64{"task": 4}, b.fail
}

func TestTaskSummaryRechecksOnePageWithoutRefreshingSource(t *testing.T) {
	source, backend, store, _, service, item, revoked := fixture(t)
	ctx := t.Context()
	port := &batchSummaryBackend{summaryBackend: &summaryBackend{taskBackend: backend}}
	source.tasks = port
	for i := 1; i < 100; i++ {
		current := item
		current.ItemID = fmt.Sprintf("item-%03d", i)
		if i == 1 {
			current.SourceRef.ResourceID = "missing"
		}
		if i == 2 {
			current.SourceRef.ExecutionGeneration--
		}
		if err := store.UpsertItem(ctx, current); err != nil {
			t.Fatal(err)
		}
	}
	scope := intent(item).Scope
	options := interaction.ListOptions{Summary: true, Limit: 100}
	page, err := service.List(ctx, scope, options)
	if err != nil || port.calls != 1 || port.ids != 100 || port.executionReads != 0 || page.KnownCount != 98 || page.SnapshotVersion != "" {
		t.Fatalf("batch=%d ids=%d live=%d count=%d revision=%q err=%v", port.calls, port.ids, port.executionReads, page.KnownCount, page.SnapshotVersion, err)
	}
	for _, entry := range page.Items {
		if entry.SourceRef.ResourceID != "task" || entry.SourceRef.ExecutionGeneration != 4 || len(entry.Actions) != 0 || entry.Freshness != "stale" {
			t.Fatalf("unsafe summary %+v", entry)
		}
	}
	port.fail = interaction.ErrUnavailable
	if page, err = service.List(ctx, scope, options); !errors.Is(err, interaction.ErrUnavailable) || len(page.Items) != 0 || port.executionReads != 0 {
		t.Fatalf("read failure returned content or refreshed runner: %v", err)
	}
	*revoked = true
	if _, err = service.List(ctx, scope, options); !errors.Is(err, interaction.ErrForbidden) || port.calls != 2 {
		t.Fatalf("revoked actor read batch: %v", err)
	}
}

func (b *summaryBackend) InteractionTaskViewRevision(_ context.Context, user, workspace string) (string, error) {
	if user != "actor" || workspace != "workspace" {
		return "", interaction.ErrForbidden
	}
	return b.revision, nil
}

func (b *summaryBackend) GetInteractionTask(ctx context.Context, workspace, id string) (taskcontract.InteractionTask, error) {
	if b.changedDuringRead {
		b.revision = "changed"
	}
	if b.missing {
		return taskcontract.InteractionTask{}, taskcontract.ErrTaskNotFound
	}
	return b.taskBackend.GetInteractionTask(ctx, workspace, id)
}

func (b *summaryBackend) GetApprovalExecution(ctx context.Context, workspace, id string) (runnerport.Execution, error) {
	b.executionReads++
	return b.taskBackend.GetApprovalExecution(ctx, workspace, id)
}

func TestSummaryUsesReadOnlyAuthorizedProjectionAndRechecksTaskVersion(t *testing.T) {
	source, backend, store, _, service, item, revoked := fixture(t)
	ctx := t.Context()
	port := &summaryBackend{taskBackend: backend, revision: "initial"}
	source.tasks = port
	scope := intent(item).Scope
	list := func() interaction.ItemPage {
		t.Helper()
		page, err := service.List(ctx, scope, interaction.ListOptions{Summary: true})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := list()
	if len(first.SnapshotVersion) != 64 || len(first.Items) != 1 || first.KnownCount != 1 || first.Coverage != "partial" || first.Count != nil {
		t.Fatalf("summary %+v", first)
	}
	summary := first.Items[0]
	if summary.Freshness != "stale" || len(summary.Actions) != 0 || summary.RequestVersion != item.RequestVersion || summary.ExpiresAt == nil || !summary.ExpiresAt.Equal(*item.ExpiresAt) {
		t.Fatalf("unsafe summary %+v", summary)
	}
	var raw map[string]any
	data, err := json.Marshal(first)
	if err != nil || json.Unmarshal(data, &raw) != nil || raw["snapshotVersion"] != nil || raw["SnapshotVersion"] != nil {
		t.Fatalf("unexpected public summary: %s %v", data, err)
	}
	stored, err := store.GetStoredItem(ctx, scope.WorkspaceID, item.ItemID)
	if err != nil || !stored.ObservedAt.Equal(item.ObservedAt) || len(stored.Actions) == 0 || list().SnapshotVersion != first.SnapshotVersion || port.executionReads != 0 {
		t.Fatalf("list touched runner or rewrote source projection: %+v %v", stored, err)
	}
	*revoked = true
	if _, err = service.List(ctx, scope, interaction.ListOptions{Summary: true}); !errors.Is(err, interaction.ErrForbidden) {
		t.Fatalf("revoked actor retained access: %v", err)
	}
	*revoked = false
	port.changedDuringRead = true
	if page := list(); page.SnapshotVersion != "" {
		t.Fatal("changed task version certified a mixed page")
	}
	port.changedDuringRead = false
	port.missing = true
	if page := list(); len(page.Items) != 0 || page.SnapshotVersion == first.SnapshotVersion {
		t.Fatalf("deleted task remained visible: %+v", page)
	}
	port.missing = false
	port.revision = ""
	if page := list(); page.SnapshotVersion != "" || port.executionReads != 0 || len(page.Items) != 1 || page.Items[0].Freshness != "stale" || len(page.Items[0].Actions) != 0 {
		t.Fatalf("unversioned summary refreshed the source or enabled reuse: %+v", page)
	}
	port.revision = "available"
	if detail, err := service.GetItem(ctx, scope, item.ItemID); err != nil || len(detail.Actions) == 0 || port.executionReads != 1 {
		t.Fatalf("live detail disabled: %+v %v", detail, err)
	}
}
