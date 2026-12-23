package gateway

import (
	"context"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
)

func (r *RunnerRelay) ReadDiagnosticLogs(ctx context.Context, request *runnerv1.ReadDiagnosticLogsRequest) (*runnerv1.ReadDiagnosticLogsResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = connection.Close() }() // RPC 结果已返回，连接释放不改变读取结果。
	return client.ReadDiagnosticLogs(ctx, request)
}
