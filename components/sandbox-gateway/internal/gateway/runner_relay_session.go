package gateway

import (
	"context"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
)

func (r *RunnerRelay) TaskWorkspace(ctx context.Context, request *runnerv1.TaskWorkspaceRequest) (*runnerv1.TaskWorkspaceResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = connection.Close() }()
	return client.TaskWorkspace(ctx, request)
}

func (r *RunnerRelay) ReadSessionComposer(ctx context.Context, request *runnerv1.ReadSessionComposerRequest) (*runnerv1.ReadSessionComposerResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = connection.Close() }()
	return client.ReadSessionComposer(ctx, request)
}

func (r *RunnerRelay) GetCommandResult(ctx context.Context, request *runnerv1.GetCommandResultRequest) (*runnerv1.GetCommandResultResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = connection.Close() }()
	return client.GetCommandResult(ctx, request)
}
