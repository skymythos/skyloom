package knowledgesync

import (
	"context"
	"encoding/json"
	"slices"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

// TaskPrincipal projects an IAM principal into a Knowledge domain principal.
func TaskPrincipal(value identity.Principal) knowledge.Principal {
	result := knowledge.Principal{SubjectID: value.SubjectID, WorkspaceIDs: append([]string(nil), value.WorkspaceIDs...), WorkspaceOrganizations: map[string]string{}, SystemAdmin: value.IsPlatformAdmin()}
	for _, membership := range value.Memberships {
		if membership.OrganizationID != "" && !slices.Contains(result.OrganizationIDs, membership.OrganizationID) {
			result.OrganizationIDs = append(result.OrganizationIDs, membership.OrganizationID)
		}
		result.WorkspaceOrganizations[membership.WorkspaceID] = membership.OrganizationID
		found := false
		for _, workspaceID := range result.WorkspaceIDs {
			found = found || workspaceID == membership.WorkspaceID
		}
		if !found {
			result.WorkspaceIDs = append(result.WorkspaceIDs, membership.WorkspaceID)
		}
		if membership.Role == identity.WorkspaceAdmin {
			result.WorkspaceAdminIDs = append(result.WorkspaceAdminIDs, membership.WorkspaceID)
		}
		if membership.Role == identity.WorkspaceViewer {
			result.WorkspaceViewerIDs = append(result.WorkspaceViewerIDs, membership.WorkspaceID)
		}
	}
	return result
}

// RecallSearcher executes workspace-scoped Knowledge recall queries.
type RecallSearcher interface {
	Search(context.Context, knowledge.Principal, string, int) ([]knowledge.SearchHit, error)
}

// NewRecallQueryExecutor builds the workspace_agent query tool executor for knowledge_recall.
func NewRecallQueryExecutor(service RecallSearcher) workspaceagent.QueryToolExecutor {
	return workspaceagent.QueryToolExecutorFunc(func(ctx context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok || principal.IsService() || !principal.CanAccessWorkspace(call.WorkspaceID) {
			return nil, workspaceagent.ErrQueryToolAuthorization
		}
		input, err := decodeKnowledgeRecall(call)
		if err != nil {
			return nil, err
		}
		knowledgePrincipal := TaskPrincipal(principal)
		knowledgePrincipal.WorkspaceIDs = []string{call.WorkspaceID}
		knowledgePrincipal.WorkspaceAdminIDs = nil
		knowledgePrincipal.WorkspaceOrganizations = map[string]string{}
		for _, membership := range principal.Memberships {
			if membership.WorkspaceID != call.WorkspaceID {
				continue
			}
			knowledgePrincipal.WorkspaceOrganizations[call.WorkspaceID] = membership.OrganizationID
			if membership.Role == identity.WorkspaceAdmin {
				knowledgePrincipal.WorkspaceAdminIDs = []string{call.WorkspaceID}
			}
		}
		if call.ConversationID != "" {
			return executeSessionRecall(ctx, service, knowledgePrincipal, call, input)
		}
		return executeTransientRecall(ctx, service, knowledgePrincipal, input)
	})
}

func executeTransientRecall(ctx context.Context, service RecallSearcher, principal knowledge.Principal, input knowledgeRecallInput) (json.RawMessage, error) {
	var hits []knowledge.SearchHit
	var err error
	if input.KnowledgeBaseID != "" {
		scoped, ok := service.(interface {
			SearchInBase(context.Context, knowledge.Principal, string, string, int) ([]knowledge.SearchHit, error)
		})
		if !ok {
			return nil, workspaceagent.ErrQueryToolUnavailable
		}
		hits, err = scoped.SearchInBase(ctx, principal, input.KnowledgeBaseID, input.Query, input.Limit)
	} else {
		hits, err = service.Search(ctx, principal, input.Query, input.Limit)
	}
	if err != nil {
		return knowledgeRecallFailure(err)
	}
	if hits == nil {
		hits = []knowledge.SearchHit{}
	}
	return json.Marshal(map[string]any{"status": "ok", "hits": hits, "count": len(hits)})
}
