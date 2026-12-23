package workspaceagent

import (
	"context"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) workbenchDispatchCycleFacts(ctx context.Context, t workbenchTarget, repo projectWorkbenchRepository) ([]workbenchCycleEvent, []dispatchRecord, error) {
	events, err := repo.WorkbenchCycleEvents(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	authority, err := a.workbenchRunnerAuthority(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	if authority == nil {
		return a.legacyWorkbenchCycleRecords(ctx, t, events)
	}
	p, err := a.runnerWorkbenchPrincipal(ctx, t.UserID)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := a.loadWorkbenchSource(ctx, p, t)
	if err != nil {
		return nil, nil, err
	}
	if snapshot.DispatchAuthority == nil || *snapshot.DispatchAuthority != *authority {
		return nil, nil, ErrForbidden
	}
	current, err := a.runnerCycleSourceEvents(ctx, p, t, snapshot)
	if err != nil {
		return nil, nil, err
	}
	events = append(events, current...)
	records := make([]dispatchRecord, 0, len(snapshot.Dispatches))
	for _, value := range snapshot.Dispatches {
		records = append(records, dispatchRecord{AcceptedAt: value.AcceptedAt, Operation: ProjectThreadDispatchOperation{OrganizationID: authority.OrganizationID, UserID: authority.UserID, ID: value.OperationID, Revision: value.Revision, Phase: value.Phase, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, ProjectThreadDispatchRequest: ProjectThreadDispatchRequest{WorkItemID: value.WorkItemID, OperationRevision: value.OperationRevision}}})
	}
	return uniqueCycleEvents(events), records, nil
}

func (a *Application) workbenchRunnerAuthority(ctx context.Context, t workbenchTarget) (*native.ProjectDispatchAuthority, error) {
	registry, ok := a.dispatches.(runnerDispatchRegistry)
	if !ok {
		return nil, nil
	}
	return registry.RunnerDispatchAuthority(ctx, native.ProjectDispatchAuthority{OrganizationID: t.OrganizationID, UserID: t.UserID, WorkspaceID: t.Scope.WorkspaceID, ProjectID: t.Scope.ProjectID, ParentConversationID: t.Scope.ParentConversationID})
}

func (a *Application) runnerWorkbenchPrincipal(ctx context.Context, user string) (iam.Principal, error) {
	if p, ok := iam.PrincipalFromContext(ctx); ok {
		return p, nil
	}
	if a.dispatchPrincipals == nil {
		return iam.Principal{}, ErrCapabilityUnavailable
	}
	return a.dispatchPrincipals.ResolveActivePrincipal(ctx, user)
}

func (a *Application) legacyWorkbenchCycleRecords(ctx context.Context, t workbenchTarget, events []workbenchCycleEvent) ([]workbenchCycleEvent, []dispatchRecord, error) {
	records, err := a.dispatches.ListDispatches(ctx, t.UserID, t.Scope.WorkspaceID, t.Scope.ProjectID, t.Scope.ParentConversationID)
	return events, records, err
}

func (a *Application) runnerCycleSourceEvents(ctx context.Context, p iam.Principal, t workbenchTarget, snapshot api.ProjectThreadSnapshot) ([]workbenchCycleEvent, error) {
	events := []workbenchCycleEvent{}
	after := snapshot.RetainedAfter
	for after < snapshot.Watermark {
		page, err := a.loadWorkbenchRunnerPage(ctx, p, t, after)
		if err != nil {
			return nil, err
		}
		if page.ResetRequired || page.NextCursor <= after {
			return events, nil
		}
		for _, event := range page.Events {
			if event.Sequence > snapshot.Watermark {
				continue
			}
			if event.DispatchID != "" && event.DispatchRevision > 0 && strings.HasPrefix(event.Type, "dispatch.") {
				events = append(events, workbenchCycleEvent{OperationID: event.DispatchID, Revision: event.DispatchRevision, Source: event})
			}
		}
		after = page.NextCursor
	}
	return events, nil
}

func uniqueCycleEvents(values []workbenchCycleEvent) []workbenchCycleEvent {
	sort.Slice(values, func(i, j int) bool {
		if values[i].OperationID != values[j].OperationID {
			return values[i].OperationID < values[j].OperationID
		}
		return values[i].Revision < values[j].Revision
	})
	result := make([]workbenchCycleEvent, 0, len(values))
	for _, value := range values {
		if len(result) > 0 {
			previous := result[len(result)-1]
			if previous.OperationID == value.OperationID && previous.Revision == value.Revision {
				continue
			}
		}
		result = append(result, value)
	}
	return result
}
