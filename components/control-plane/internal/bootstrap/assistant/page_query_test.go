package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type assistantPageTaskReaderFunc func(context.Context, string, string) (taskcontract.Snapshot, error)

func (read assistantPageTaskReaderFunc) Snapshot(ctx context.Context, workspaceID, taskID string) (taskcontract.Snapshot, error) {
	return read(ctx, workspaceID, taskID)
}

type assistantPageKnowledgeReaderFunc func(context.Context, knowledge.Principal, string) (knowledge.Detail, error)

func (read assistantPageKnowledgeReaderFunc) GetDetail(ctx context.Context, principal knowledge.Principal, id string) (knowledge.Detail, error) {
	return read(ctx, principal, id)
}

type assistantPageFlowReaderFunc func(context.Context, string, string) (flowregistry.Definition, error)

func (read assistantPageFlowReaderFunc) Get(ctx context.Context, workspaceID, name string) (flowregistry.Definition, error) {
	return read(ctx, workspaceID, name)
}

type assistantPageWorkNodeReaderFunc func(context.Context, string) ([]stageregistry.Definition, error)

func (read assistantPageWorkNodeReaderFunc) List(ctx context.Context, workspaceID string) ([]stageregistry.Definition, error) {
	return read(ctx, workspaceID)
}

type assistantPageMarketplaceReaderFunc func(context.Context, identity.Principal, string) (assetlibrary.Asset, error)

func (read assistantPageMarketplaceReaderFunc) Get(ctx context.Context, principal identity.Principal, id string) (assetlibrary.Asset, error) {
	return read(ctx, principal, id)
}

type assistantPageCapabilityReaderFunc func(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)

func (read assistantPageCapabilityReaderFunc) List(ctx context.Context, principal identity.Principal, request capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	return read(ctx, principal, request)
}

type assistantPageSkillDraftReaderFunc func(context.Context, identity.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error)

func (read assistantPageSkillDraftReaderFunc) Get(ctx context.Context, principal identity.Principal, request skillworkspace.GetRequest) (skillworkspace.Draft, error) {
	return read(ctx, principal, request)
}

type assistantPageEnvironmentReaderFunc func(context.Context, identity.Principal, string) (environmentconfig.Environment, error)

func (read assistantPageEnvironmentReaderFunc) GetEnvironment(ctx context.Context, principal identity.Principal, id string) (environmentconfig.Environment, error) {
	return read(ctx, principal, id)
}

type assistantPageObservabilityReaderFunc func(context.Context, string, string) (observabilityrun.Run, error)

func (read assistantPageObservabilityReaderFunc) Get(ctx context.Context, workspaceID, id string) (observabilityrun.Run, error) {
	return read(ctx, workspaceID, id)
}

type assistantPageConversationReaderFunc func(context.Context, string, string, string) (workspaceagent.ConversationDetail, error)

func (read assistantPageConversationReaderFunc) GetConversation(ctx context.Context, userID, workspaceID, id string) (workspaceagent.ConversationDetail, error) {
	return read(ctx, userID, workspaceID, id)
}

type assistantPageCoworkReaderFixture struct {
	definition automation.Definition
	published  automation.Revision
	run        automation.Run
	err        error
}

func (fixture assistantPageCoworkReaderFixture) GetDefinition(context.Context, string, string) (automation.Definition, error) {
	return fixture.definition, fixture.err
}

func (fixture assistantPageCoworkReaderFixture) LatestRevision(context.Context, string, string) (automation.Revision, error) {
	if fixture.err != nil {
		return automation.Revision{}, fixture.err
	}
	if fixture.published.Definition.ID == "" {
		return automation.Revision{}, agentsservice.ErrNotFound
	}
	return fixture.published, nil
}

func (fixture assistantPageCoworkReaderFixture) GetRun(context.Context, string, string) (automation.Run, error) {
	return fixture.run, fixture.err
}

func TestAssistantPageResourceQueryProjectsOnlySafeFields(t *testing.T) {
	t.Parallel()
	const secret = "secret-marker-token-and-path"
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []identity.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: identity.WorkspaceMember}}}
	tests := []struct {
		name     string
		kind     string
		id       string
		query    *PageResourceQuery
		outcome  string
		status   string
		revision string
	}{
		{name: "task failure omits raw failure and repository", kind: "task", id: "task-a", query: &PageResourceQuery{Tasks: assistantPageTaskReaderFunc(func(context.Context, string, string) (taskcontract.Snapshot, error) {
			return taskcontract.Snapshot{TaskID: "task-a", WorkspaceID: "workspace-a", Title: "Deploy", Repository: secret, Status: taskcontract.TaskFailed, ExecutionGeneration: 3, Creation: &taskcontract.CreationProgress{Failure: &taskcontract.CreationFailure{Code: "secret", Message: secret}}}, nil
		})}, outcome: "found", status: "failed"},
		{name: "cowork definition omits graph", kind: "cowork_definition", id: "definition-a", query: &PageResourceQuery{Automation: assistantPageCoworkReaderFixture{definition: automation.Definition{ID: "definition-a", WorkspaceID: "workspace-a", Name: "Release", Description: secret, Revision: 4, Graph: automation.Graph{WorkNodes: []automation.Node{{ID: secret}}}}, published: automation.Revision{Definition: automation.Definition{ID: "definition-a", Revision: 3}}}}, outcome: "found", status: "draft_changes"},
		{name: "cowork run omits inputs nodes and failure", kind: "cowork_run", id: "run-a", query: &PageResourceQuery{Automation: assistantPageCoworkReaderFixture{run: automation.Run{ID: "run-a", WorkspaceID: "workspace-a", DefinitionID: "definition-a", DefinitionName: "Release", Revision: 4, Status: "failed", Inputs: map[string]any{"token": secret}, Failure: secret}}}, outcome: "found", status: "failed"},
		{name: "knowledge omits description", kind: "knowledge_base", id: "kb-a", query: &PageResourceQuery{Knowledge: assistantPageKnowledgeReaderFunc(func(_ context.Context, principal knowledge.Principal, id string) (knowledge.Detail, error) {
			if !principal.CanAccessWorkspace("workspace-a") || principal.CanAccessWorkspace("workspace-b") {
				t.Fatalf("knowledge principal was not narrowed: %#v", principal)
			}
			if id != "kb-a" {
				t.Fatalf("knowledge id = %q", id)
			}
			return knowledge.Detail{KnowledgeBase: knowledge.KnowledgeBase{ID: "kb-a", Name: "Runbooks", Description: secret, Status: knowledge.KnowledgeBaseActive, Revision: 5}}, nil
		})}, outcome: "found", status: "active"},
		{name: "flow projects draft metadata", kind: "flow", id: "flow-a", query: &PageResourceQuery{Flows: assistantPageFlowReaderFunc(func(context.Context, string, string) (flowregistry.Definition, error) {
			return flowregistry.Definition{Name: "flow-a", Draft: &flowregistry.Draft{Revision: 2, Spec: flowregistry.Spec{Title: "Deploy"}}}, nil
		})}, outcome: "found", status: "draft", revision: "2"},
		{name: "flow uses newest published release", kind: "flow", id: "flow-a", query: &PageResourceQuery{Flows: assistantPageFlowReaderFunc(func(context.Context, string, string) (flowregistry.Definition, error) {
			return flowregistry.Definition{Name: "flow-a", Releases: []flowregistry.Release{{Version: "2.0.0", Spec: flowregistry.Spec{Title: "Deploy"}}, {Version: "1.0.0", Spec: flowregistry.Spec{Title: "Deploy"}}}}, nil
		})}, outcome: "found", status: "published", revision: "2.0.0"},
		{name: "worknode omits prompt and environment", kind: "worknode", id: "review", query: &PageResourceQuery{WorkNodes: assistantPageWorkNodeReaderFunc(func(context.Context, string) ([]stageregistry.Definition, error) {
			return []stageregistry.Definition{{Name: "review", Draft: &stageregistry.Draft{Revision: 7, Spec: stageregistry.Spec{Title: "Review", Prompt: secret}}, Releases: []stageregistry.Release{{Version: "1.0.0"}}}}, nil
		})}, outcome: "found", status: "draft_changes", revision: "7"},
		{name: "marketplace omits content and maintainers", kind: "agent", id: "asset-a", query: &PageResourceQuery{Marketplace: assistantPageMarketplaceReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{ID: "asset-a", Kind: assetlibrary.KindAgent, DisplayName: "Reviewer", Scope: assetlibrary.ScopeWorkspace, Status: assetlibrary.StatusActive, MaintenanceWorkspaceID: "workspace-a", MaintainerUserIDs: []string{secret}, Draft: &assetlibrary.Draft{Content: json.RawMessage(`{"prompt":"` + secret + `"}`), Revision: 4}, Revision: 4}, nil
		})}, outcome: "found", status: "draft"},
		{name: "skill draft omits files and validation detail", kind: "skill", id: "workspace_private:workspace-a:skill:review", query: &PageResourceQuery{Marketplace: assistantPageMarketplaceReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{}, assetlibrary.ErrNotFound
		}), SkillDrafts: assistantPageSkillDraftReaderFunc(func(context.Context, identity.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error) {
			return skillworkspace.Draft{ID: "workspace_private:workspace-a:skill:review", DisplayName: "Review", Revision: 2, Files: []skillworkspace.File{{Path: secret, Data: []byte(secret)}}, Validation: &skillworkspace.Validation{Valid: false, Errors: []string{secret}}}, nil
		})}, outcome: "found", status: "invalid"},
		{name: "mcp capability omits manifest", kind: "mcp", id: "mcp-a", query: &PageResourceQuery{Marketplace: assistantPageMarketplaceReaderFunc(func(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{}, assetlibrary.ErrNotFound
		}), Capabilities: assistantPageCapabilityReaderFunc(func(_ context.Context, _ identity.Principal, request capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
			if request.WorkspaceID != "workspace-a" || request.Kind != capabilityregistry.KindMCP {
				t.Fatalf("capability request = %#v", request)
			}
			return []capabilityregistry.Capability{{ID: "mcp-a", Kind: capabilityregistry.KindMCP, Name: "gateway", DisplayName: "Gateway", Draft: &capabilityregistry.Draft{Revision: 3, Manifest: capabilityregistry.Manifest{Raw: secret}}}}, nil
		})}, outcome: "found", status: "draft"},
		{name: "environment omits instructions and capabilities", kind: "environment", id: "env-a", query: &PageResourceQuery{Environments: assistantPageEnvironmentReaderFunc(func(context.Context, identity.Principal, string) (environmentconfig.Environment, error) {
			return environmentconfig.Environment{ID: "env-a", WorkspaceID: "workspace-a", Name: "Production", Instructions: secret, Capabilities: []environmentconfig.Capability{{Name: secret, Digest: secret}}, Revision: 6}, nil
		})}, outcome: "found", status: "configured"},
		{name: "observability omits provider trace and model", kind: "observability_run", id: "run-observe", query: &PageResourceQuery{Observability: assistantPageObservabilityReaderFunc(func(context.Context, string, string) (observabilityrun.Run, error) {
			return observabilityrun.Run{RunID: "run-observe", WorkspaceID: "workspace-a", Title: "Deploy", Status: "failed", Availability: observabilityrun.AvailabilityPartial, ProviderID: secret, ModelID: secret, TraceID: secret, AggregateVersion: 2}, nil
		})}, outcome: "found", status: "failed"},
		{name: "conversation omits messages turns and events", kind: "conversation", id: "conversation-a", query: &PageResourceQuery{Conversations: assistantPageConversationReaderFunc(func(_ context.Context, userID, workspaceID, id string) (workspaceagent.ConversationDetail, error) {
			if userID != "user-a" || workspaceID != "workspace-a" || id != "conversation-a" {
				t.Fatalf("conversation scope = %q %q %q", userID, workspaceID, id)
			}
			return workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: id, UserID: userID, WorkspaceID: workspaceID, Title: "Help", ActionModeRevision: 2}, Messages: []workspaceagent.Message{{Text: secret}}, Turns: []workspaceagent.Turn{{Status: workspaceagent.TurnFailed, Text: secret}, {Status: workspaceagent.TurnSucceeded, Text: secret}}}, nil
		})}, outcome: "found", status: string(workspaceagent.TurnSucceeded), revision: "2"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := test.query.QueryAssistantPageResource(t.Context(), principal, workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: test.kind, ID: test.id})
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != test.outcome || result.Status != test.status || result.Kind != test.kind || result.ID != test.id || len(result.NextSteps) == 0 {
				t.Fatalf("result = %#v", result)
			}
			if test.revision != "" && result.Revision != test.revision {
				t.Fatalf("revision = %q, want %q", result.Revision, test.revision)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("diagnostic leaked a secret field: %s", encoded)
			}
		})
	}
}

func TestAssistantPageResourceQueryReportsFailureClassesWithoutRawErrors(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a", "workspace-b"}}
	tests := []struct {
		name    string
		request workspaceagent.AssistantPageResourceQueryRequest
		query   *PageResourceQuery
		outcome string
		marker  string
	}{
		{name: "not found", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "task", ID: "missing"}, query: &PageResourceQuery{Tasks: assistantPageTaskReaderFunc(func(context.Context, string, string) (taskcontract.Snapshot, error) {
			return taskcontract.Snapshot{}, taskcontract.ErrTaskNotFound
		})}, outcome: "not_found", marker: "not_found"},
		{name: "dependency unavailable", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "task", ID: "task-a"}, query: &PageResourceQuery{Tasks: assistantPageTaskReaderFunc(func(context.Context, string, string) (taskcontract.Snapshot, error) {
			return taskcontract.Snapshot{}, errors.New("postgres password=secret-marker")
		})}, outcome: "unavailable", marker: "dependency_unavailable"},
		{name: "domain permission denied", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "knowledge_base", ID: "kb-a"}, query: &PageResourceQuery{Knowledge: assistantPageKnowledgeReaderFunc(func(context.Context, knowledge.Principal, string) (knowledge.Detail, error) {
			return knowledge.Detail{}, knowledge.ErrForbidden
		})}, outcome: "forbidden", marker: "permission_denied"},
		{name: "unsupported session", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "observability_session", ID: "session-a"}, query: &PageResourceQuery{}, outcome: "unsupported", marker: "capability_unavailable"},
		{name: "unknown kind", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "unknown", ID: "resource-a"}, query: &PageResourceQuery{}, outcome: "unsupported", marker: "capability_unavailable"},
		{name: "other workspace environment", request: workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "environment", ID: "env-b"}, query: &PageResourceQuery{Environments: assistantPageEnvironmentReaderFunc(func(context.Context, identity.Principal, string) (environmentconfig.Environment, error) {
			return environmentconfig.Environment{ID: "env-b", WorkspaceID: "workspace-b", Name: "Other", Revision: 1}, nil
		})}, outcome: "forbidden", marker: "permission_denied"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := test.query.QueryAssistantPageResource(t.Context(), principal, test.request)
			if err != nil {
				t.Fatal(err)
			}
			encoded, _ := json.Marshal(result)
			if result.Outcome != test.outcome || result.FailureCategory != test.marker || strings.Contains(string(encoded), "secret-marker") {
				t.Fatalf("result = %s", encoded)
			}
		})
	}
}

func TestAssistantPageResourceQueryRejectsUnboundPrincipal(t *testing.T) {
	t.Parallel()
	query := &PageResourceQuery{Tasks: assistantPageTaskReaderFunc(func(context.Context, string, string) (taskcontract.Snapshot, error) {
		t.Fatal("domain reader must not be called")
		return taskcontract.Snapshot{}, nil
	})}
	_, err := query.QueryAssistantPageResource(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}, workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "task", ID: "task-a"})
	if !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("error = %v", err)
	}
}
