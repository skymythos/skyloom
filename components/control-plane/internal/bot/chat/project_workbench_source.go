package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workbench"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) loadWorkbenchSource(ctx context.Context, p iam.Principal, t workbenchTarget) (api.ProjectThreadSnapshot, error) {
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.snapshot", WorkspaceID: t.Scope.WorkspaceID, ProjectID: t.Scope.ProjectID, ConversationID: t.Scope.ParentConversationID})
	var source api.ProjectThreadSnapshot
	if err != nil {
		return source, err
	}
	if json.Unmarshal(raw, &source) != nil || source.SchemaVersion != 1 || source.WorkspaceID != t.Scope.WorkspaceID || source.ProjectID != t.Scope.ProjectID || source.ParentConversationID != t.Scope.ParentConversationID {
		return source, ErrAgentServerUnavailable
	}
	if !workbench.ValidThreads(source.Threads, t.Scope) {
		return api.ProjectThreadSnapshot{}, ErrForbidden
	}
	return source, nil
}
func workbenchSourceStart(old api.ProjectWorkbenchSnapshot, source api.ProjectThreadSnapshot, t workbenchTarget) (uint64, error) {
	if old.Scope.Key != t.Scope.Key || old.SchemaVersion != 1 {
		return 0, nil
	}
	if source.Watermark < old.SourceCursor {
		return 0, errWorkbenchSourceRegression
	}
	return old.SourceCursor, nil
}
func (a *Application) loadWorkbenchRunnerPage(ctx context.Context, p iam.Principal, t workbenchTarget, after uint64) (api.ProjectSourceEvents, error) {
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.events", WorkspaceID: t.Scope.WorkspaceID, ProjectID: t.Scope.ProjectID, ConversationID: t.Scope.ParentConversationID, AfterCursor: after, Limit: 200})
	var page api.ProjectSourceEvents
	if err != nil {
		return page, err
	}
	if json.Unmarshal(raw, &page) != nil {
		return page, ErrAgentServerUnavailable
	}
	return page, nil
}
func filterWorkbenchSourceEvents(events []api.ProjectSourceEvent, t workbenchTarget, watermark uint64) ([]api.ProjectSourceEvent, bool, error) {
	filtered := []api.ProjectSourceEvent{}
	for _, event := range events {
		if event.WorkspaceID != t.Scope.WorkspaceID || event.ProjectID != t.Scope.ProjectID {
			return nil, false, ErrForbidden
		}
		if event.SchemaVersion != 1 {
			return nil, true, nil
		}
		if event.Sequence <= watermark && (event.ParentConversationID == "" || event.ParentConversationID == t.Scope.ParentConversationID) {
			filtered = append(filtered, event)
		}
	}
	return filtered, false, nil
}
