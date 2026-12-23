package application

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (a *roleAutoRuntime) ListRunnerProjectDispatchSources(ctx context.Context, scope workspaceagent.ProjectThreadDispatchStopScope, authority native.ProjectDispatchAuthority) ([]string, error) {
	ref, err := a.runnerDispatchStopRef(ctx, scope, authority, "")
	if err != nil {
		return nil, err
	}
	return a.dispatchReclamation.ReclaimDispatchSources(ctx, ref, authority)
}

func (a *roleAutoRuntime) StopRunnerProjectDispatchSource(ctx context.Context, scope workspaceagent.ProjectThreadDispatchStopScope, authority native.ProjectDispatchAuthority, source string) error {
	if source == "" {
		return workspaceagent.ErrForbidden
	}
	ref, err := a.runnerDispatchStopRef(ctx, scope, authority, source)
	if err != nil {
		return err
	}
	return a.dispatchReclamation.ReclaimDispatchSource(ctx, ref, authority)
}

func (a *roleAutoRuntime) runnerDispatchStopRef(ctx context.Context, scope workspaceagent.ProjectThreadDispatchStopScope, authority native.ProjectDispatchAuthority, source string) (conversationworkspace.RegisteredTurn, error) {
	if a.dispatchReclamation == nil || !dispatchStopAuthorityMatches(scope, authority) {
		return conversationworkspace.RegisteredTurn{}, workspaceagent.ErrForbidden
	}
	root, err := a.repo.GetRoot(ctx, scope.RootID)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if !dispatchStopRootMatches(root, scope) {
		return conversationworkspace.RegisteredTurn{}, workspaceagent.ErrForbidden
	}
	coordinator, err := a.repo.Coordinator(ctx, root.ID)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	ref, err := registeredCoordinatorTurn(root, coordinator)
	ref.SourceTurnID = source
	return ref, err
}

func dispatchStopAuthorityMatches(scope workspaceagent.ProjectThreadDispatchStopScope, authority native.ProjectDispatchAuthority) bool {
	return authority.Epoch != 0 && authority.UserID == scope.UserID && authority.OrganizationID == scope.OrganizationID && authority.WorkspaceID == scope.WorkspaceID && authority.ProjectID == scope.ProjectID && authority.ParentConversationID == scope.ParentConversationID
}

func (a *roleAutoRuntime) authorizeDispatchStopReclamation(ctx context.Context, expected conversationworkspace.RegisteredTurn) (conversationworkspace.RegisteredTurn, error) {
	root, err := a.repo.GetRoot(ctx, expected.RootID)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if !validDispatchStopRoot(root) {
		return conversationworkspace.RegisteredTurn{}, workspaceagent.ErrForbidden
	}
	coordinator, err := a.repo.CoordinatorRegistration(ctx, expected.RegistrationID)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if !dispatchStopCoordinatorMatches(root, coordinator) {
		return conversationworkspace.RegisteredTurn{}, workspaceagent.ErrForbidden
	}
	canonical, err := registeredCoordinatorTurn(root, coordinator)
	canonical.SourceTurnID = expected.SourceTurnID
	if err != nil || canonical != expected {
		return conversationworkspace.RegisteredTurn{}, workspaceagent.ErrForbidden
	}
	if expected.SourceTurnID != "" {
		scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: root.ID, UserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ProjectID: root.Project.ID, ParentConversationID: root.ConversationID}
		if err = a.AuthorizeProjectThreadDispatchStop(ctx, scope, expected.SourceTurnID); err != nil {
			return conversationworkspace.RegisteredTurn{}, err
		}
	}
	return canonical, nil
}

func validDispatchStopRoot(root collaborationrun.Root) bool {
	return dispatchRootStopped(root.State) && root.ContractVersion == collaborationrun.ContractFusionBot && root.Project.Authority == collaborationrun.ProjectExecution
}

func dispatchStopCoordinatorMatches(root collaborationrun.Root, coordinator collaborationrun.CoordinatorActivation) bool {
	return coordinator.RootID == root.ID && coordinator.SessionID == root.ConversationID && coordinator.SessionID == root.CoordinatorSessionID
}

func dispatchRootStopped(state collaborationrun.RootState) bool {
	return state == collaborationrun.RootCancelling || state == collaborationrun.RootCancelled || state == collaborationrun.RootFailed || state == collaborationrun.RootExpired
}
