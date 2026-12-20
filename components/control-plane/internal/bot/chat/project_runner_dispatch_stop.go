package workspaceagent

import (
	"context"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type runnerProjectDispatchStopAuthority interface {
	ListRunnerProjectDispatchSources(context.Context, ProjectThreadDispatchStopScope, native.ProjectDispatchAuthority) ([]string, error)
	StopRunnerProjectDispatchSource(context.Context, ProjectThreadDispatchStopScope, native.ProjectDispatchAuthority, string) error
}

func (a *Application) stopRunnerDispatchSources(ctx context.Context, scope ProjectThreadDispatchStopScope, authority ProjectThreadDispatchStopAuthority) (bool, error) {
	registry, ok := a.dispatches.(runnerDispatchRegistry)
	if !ok {
		return false, nil
	}
	owner, err := registry.RunnerDispatchAuthority(ctx, native.ProjectDispatchAuthority{OrganizationID: scope.OrganizationID, UserID: scope.UserID, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ParentConversationID: scope.ParentConversationID})
	if err != nil {
		return true, err
	}
	if owner == nil {
		return false, nil
	}
	stopper, ok := authority.(runnerProjectDispatchStopAuthority)
	if !ok {
		return true, ErrCapabilityUnavailable
	}
	sources, err := stopper.ListRunnerProjectDispatchSources(ctx, scope, *owner)
	if err != nil {
		return true, err
	}
	var result error
	for _, source := range sources {
		checkErr := authority.AuthorizeProjectThreadDispatchStop(ctx, scope, source)
		if errors.Is(checkErr, ErrNotFound) {
			continue
		}
		if checkErr == nil {
			checkErr = stopper.StopRunnerProjectDispatchSource(ctx, scope, *owner, source)
		}
		result = errors.Join(result, checkErr)
	}
	return true, result
}
