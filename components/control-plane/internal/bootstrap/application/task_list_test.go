package application

import (
	"context"
	"errors"
	"fmt"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type pagedTaskReaderFixture struct {
	workspaceTaskServiceFixture
	failPage int
	truncate bool
}

func (r pagedTaskReaderFixture) List(ctx context.Context, query taskcontract.ListQuery) (taskcontract.ListPage, error) {
	if query.Page == r.failPage {
		return taskcontract.ListPage{}, errors.New("page unavailable")
	}
	if r.truncate && query.Page > 1 {
		return taskcontract.ListPage{Total: len(r.tasks)}, nil
	}
	return r.workspaceTaskServiceFixture.List(ctx, query)
}

func TestInternalTaskListReadsAllPagesAndRejectsPartialSuccess(t *testing.T) {
	t.Parallel()
	reader := pagedTaskReaderFixture{}
	for n := range 101 {
		reader.tasks = append(reader.tasks, taskcontract.Snapshot{TaskID: fmt.Sprintf("task-%d", n)})
	}
	values, err := listWorkspaceTasks(t.Context(), reader, "workspace")
	if err != nil || len(values) != 101 || values[100].TaskID != "task-100" {
		t.Fatalf("internal list was truncated: %+v %v", values, err)
	}
	reader.failPage = 2
	if values, err = listWorkspaceTasks(t.Context(), reader, "workspace"); err == nil || len(values) != 0 {
		t.Fatal("failed second page returned a partial success")
	}
	reader.failPage, reader.truncate = 0, true
	if values, err = listWorkspaceTasks(t.Context(), reader, "workspace"); err == nil || len(values) != 0 {
		t.Fatal("empty second page returned an incomplete success")
	}
}
