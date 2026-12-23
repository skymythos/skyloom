package integrations

import (
	"context"
	"errors"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type TaskListReader interface {
	List(context.Context, taskcontract.ListQuery) (taskcontract.ListPage, error)
}

// listWorkspaceTasks 为内部查询读取完整分页；任何后页失败都不返回误导的部分列表。
func ListWorkspaceTasks(ctx context.Context, reader TaskListReader, workspaceID string) ([]taskcontract.Snapshot, error) {
	values := []taskcontract.Snapshot{}
	for page := 1; ; page++ {
		result, err := reader.List(ctx, taskcontract.ListQuery{WorkspaceID: workspaceID, Page: page, Size: 100})
		if err != nil {
			return nil, err
		}
		values = append(values, result.Tasks...)
		if len(values) >= result.Total {
			return values, nil
		}
		if len(result.Tasks) == 0 {
			return nil, errors.New("incomplete task list pagination")
		}
	}
}
