package runnerport

import (
	"context"
	"fmt"

	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

// TaskWorkspaceClient performs one bounded operation against the precisely scoped Task workspace.
type TaskWorkspaceClient interface {
	TaskWorkspace(context.Context, taskworkspace.Request, string) (taskworkspace.Response, error)
}

// TaskWorkspaceError carries a stable file-operation code across the Runner boundary.
type TaskWorkspaceError struct{ Code string }

func (e *TaskWorkspaceError) Error() string {
	if e == nil {
		return "task workspace operation failed"
	}
	return fmt.Sprintf("task workspace operation failed: %s", e.Code)
}
