package agentsservice

import (
	"context"
	"errors"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type toolWorker struct {
	fakeWorker
	page    automation.ToolSyncPage
	after   uint64
	failure error
}

func (w *toolWorker) ToolCalls(_ context.Context, _, _ string, after uint64) (automation.ToolSyncPage, error) {
	w.after = after
	return w.page, w.failure
}

// 终态同步尚未排空时拒绝保存终态；重传不会跳过未提交的修订，采集失败不会被当空页。
func TestToolSyncDrainsBeforeTerminalAndRejectsInvalidPage(t *testing.T) {
	store := coworkTestStore(t)
	run := toolRun(t, store)
	run.Status = "succeeded"
	worker := &toolWorker{page: automation.ToolSyncPage{Calls: []automation.ToolCall{{ID: "call", RuntimeGeneration: 1, Generation: 1, Sequence: 1}}, Next: 1, HasMore: true}}
	service := Service{Store: store, Workers: worker}
	if err := service.syncToolCalls(t.Context(), t.Context(), run); !errors.Is(err, errToolSyncPending) {
		t.Fatal(err)
	}
	seq, err := store.ToolCursor(t.Context(), "w", run.ID, 1)
	if err != nil || seq != 1 {
		t.Fatal(seq, err)
	}
	worker.page = automation.ToolSyncPage{Calls: []automation.ToolCall{}, Next: 1}
	if err = service.syncToolCalls(t.Context(), t.Context(), run); err != nil || worker.after != 1 {
		t.Fatal(worker.after, err)
	}
	for _, page := range []automation.ToolSyncPage{{Next: 2}, {Next: 1, HasMore: true}, {Calls: []automation.ToolCall{{ID: "bad", RuntimeGeneration: 2, Sequence: 2}}, Next: 2}, {Calls: []automation.ToolCall{{ID: "old", RuntimeGeneration: 1, Sequence: 1}}, Next: 1}} {
		worker.page = page
		if err = service.syncToolCalls(t.Context(), t.Context(), run); !errors.Is(err, ErrConflict) {
			t.Fatal(page, err)
		}
	}
	worker.failure = ErrUnavailable
	if err = service.syncToolCalls(t.Context(), t.Context(), run); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	run.TraceVersion = 0
	if err = service.syncToolCalls(t.Context(), t.Context(), run); err != nil {
		t.Fatal(err)
	}
}
