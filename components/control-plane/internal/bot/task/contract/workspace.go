package taskcontract

import (
	"context"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

// TaskWorkspaceService 每次都核验当前 Task 所有者和精确 stage 绑定。
type TaskWorkspaceService interface {
	TaskWorkspace(context.Context, iam.Principal, taskworkspace.Request) (taskworkspace.Response, error)
}
