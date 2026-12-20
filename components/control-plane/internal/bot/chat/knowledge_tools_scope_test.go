package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/google/uuid"
)

func knowledgeBaseFor(t *testing.T, f *knowledgeToolsFixture, user, workspace, organization string, scope knowledge.KnowledgeScope) knowledge.KnowledgeBase {
	t.Helper()
	actor := knowledge.Principal{SubjectID: user, SystemAdmin: true, OrganizationIDs: []string{organization}, WorkspaceIDs: []string{workspace}, WorkspaceOrganizations: map[string]string{workspace: organization}}
	if _, err := f.service.GetOrganizationRuntime(t.Context(), actor, organization); errors.Is(err, knowledge.ErrNotFound) {
		if _, err := f.service.ConfigureOrganizationRuntime(t.Context(), actor, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: organization, BaseURL: "https://knowledge.invalid", APIKey: "test-runtime"}); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	if scope == knowledge.KnowledgeScopeSelf {
		// 直接注入历史个人库，保留原有所有者和后端命名空间。
		id := uuid.NewString()
		namespace := "kb_" + strings.ReplaceAll(id, "-", "")
		target := knowledge.BackendTarget{OrganizationID: organization, Namespace: namespace, KnowledgeBaseID: strings.ReplaceAll(id, "-", ""), Scope: scope, OwnerID: user, WorkspaceID: workspace}
		draft, err := f.backend.CreateDraft(t.Context(), target, knowledge.CreateDraftRequest{Namespace: namespace, Scope: scope, OwnerID: user, WorkspaceID: workspace, Name: "private-sentinel-" + user})
		if err != nil {
			t.Fatal(err)
		}
		base := knowledge.KnowledgeBase{ID: id, OrganizationID: organization, OwnerWorkspaceID: workspace, OwnerSubjectID: user, Scope: scope, Name: "private-sentinel-" + user, DraftBackendKBID: draft.ID, Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: user}
		if err := f.repository.CreateKnowledgeBase(t.Context(), base); err != nil {
			t.Fatal(err)
		}
		return base
	}
	base, err := f.service.CreateKnowledgeBase(t.Context(), actor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: workspace, Scope: scope, Name: "private-sentinel-" + user})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func TestKnowledgeWritesStayInWorkspaceOrganizationAndPersonalOwnerScope(t *testing.T) {
	for _, name := range []string{"workspace", "organization", "personal-owner"} {
		t.Run(name, func(t *testing.T) {
			f := newKnowledgeToolsFixture(t)
			user, workspace, organization, scope := "user-a", "workspace-a", "org-a", knowledge.KnowledgeScopeWorkspace
			switch name {
			case "workspace":
				workspace = "workspace-b"
			case "organization":
				organization = "org-b"
			case "personal-owner":
				user, scope = "user-b", knowledge.KnowledgeScopeSelf
			}
			base := knowledgeBaseFor(t, f, user, workspace, organization, scope)
			tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
			input := knowledgeSaveInput(f)
			input["knowledgeBaseId"] = base.ID
			output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input)
			if output["code"] != "knowledge.forbidden" || f.backend.stores != 0 {
				t.Fatalf("跨作用域写入: %#v, stores=%d", output, f.backend.stores)
			}
			listed := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{})
			if listed["count"] != float64(1) {
				t.Fatalf("查询泄漏其它作用域: %#v", listed)
			}
		})
	}
}

func TestKnowledgeToolSchemaRejectsForgedAuthorityAndMissingVersions(t *testing.T) {
	for _, field := range []string{"workspaceId", "subjectId", "organizationId", "baseURL", "apiKey", "missing-version", "missing-path"} {
		t.Run(field, func(t *testing.T) {
			f := newKnowledgeToolsFixture(t)
			tools, _ := discoveryEntryTools(t, f.discoveryFixture, t.Context(), "runtime")
			input := knowledgeSaveInput(f)
			switch field {
			case "missing-version":
				delete(input, "expectedRevision")
			case "missing-path":
				delete(input, "path")
			default:
				input[field] = "foreign"
			}
			call := discoveryCall(f.discoveryFixture, "knowledge_document_save__v1", knowledgeArguments(t, input))
			if _, err := localTool(tools, call.Name).Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || f.backend.stores != 0 {
				t.Fatalf("模型覆盖权限或未冻结版本: %v", err)
			}
		})
	}
}

func TestCachedKnowledgeToolsStopAfterMembershipRevocationOrTurnCancellation(t *testing.T) {
	for _, change := range []string{"revoked", "in-place-role", "finished", "lifetime", "call-canceled", "foreign-turn", "foreign-workspace"} {
		t.Run(change, func(t *testing.T) {
			f := newKnowledgeToolsFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			tools, _ := discoveryEntryTools(t, f.discoveryFixture, ctx, "runtime")
			call := discoveryCall(f.discoveryFixture, "knowledge_document_save__v1", knowledgeArguments(t, knowledgeSaveInput(f)))
			switch change {
			case "revoked":
				f.principals.principal.Memberships, f.principals.principal.WorkspaceIDs = nil, nil
			case "in-place-role":
				f.principals.principal.Memberships[0].Role = iam.WorkspaceMember
			case "finished":
				service, err := workspaceagent.New(f.repo)
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err = service.CancelTurn(t.Context(), "user-a", f.run.WorkspaceID, f.run.ConversationID, f.run.TurnID, f.lease.Turn.Revision); err != nil {
					t.Fatal(err)
				}
			case "lifetime", "call-canceled":
				cancel()
			case "foreign-turn":
				call.TurnID = "foreign"
			case "foreign-workspace":
				call.WorkspaceID = "workspace-b"
			}
			callCtx := t.Context()
			if change == "call-canceled" {
				callCtx = ctx
			}
			if _, err := localTool(tools, call.Name).Execute(callCtx, call); err == nil || f.backend.stores != 0 {
				t.Fatalf("失效工具仍写入: %v", err)
			}
		})
	}
}

func TestSharedKnowledgeToolsKeepWorkspaceWritesButExcludePersonalKnowledge(t *testing.T) {
	ctx, group := newGroupDiscoveryFixture(t)
	f := newKnowledgeToolsFixture(t)
	principal := f.principal
	f.discoveryFixture = group
	f.principal, f.principals.principal = principal, principal
	f.worker.ConfigPtrForTest().ProjectTools = nil
	f.worker.ConfigPtrForTest().KnowledgeTools = &workspaceagent.KnowledgeTools{Service: f.service}
	private := knowledgeBaseFor(t, f, "user-a", "workspace-a", "org-a", knowledge.KnowledgeScopeSelf)
	tools, _ := discoveryEntryTools(t, f.discoveryFixture, ctx, "runtime")
	listed := knowledgeCall(t, f, tools, "knowledge_bases_list__v1", map[string]any{})
	if listed["count"] != float64(1) {
		t.Fatalf("群上下文暴露私人知识库: %#v", listed)
	}
	input := knowledgeSaveInput(f)
	input["knowledgeBaseId"] = private.ID
	if output := knowledgeCall(t, f, tools, "knowledge_document_save__v1", input); output["code"] != "knowledge.forbidden" {
		t.Fatalf("群上下文写入私人库: %#v", output)
	}
	input["knowledgeBaseId"] = f.base.ID
	knowledgeDocument(t, knowledgeCall(t, f, tools, "knowledge_document_save__v1", input))
}

func TestKnowledgeResolverRejectsUntrustedIdentityAndUnfrozenGroupContext(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	resolver := &workspaceagent.KnowledgeTools{Service: f.service}
	principal := f.principal
	principal.Kind = iam.UserKindService
	if _, _, err := resolver.ResolveKnowledgeTools(t.Context(), principal, f.lease.Turn); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("服务身份获得知识写入工具")
	}
	turn := f.lease.Turn
	turn.PersonalMemorySnapshotID, turn.Instructions = workspaceagent.SharedContextSnapshotID, nil
	if tools, prompt, err := resolver.ResolveKnowledgeTools(t.Context(), f.principal, turn); err != nil || len(tools) != 0 || prompt != "" {
		t.Fatal("未冻结的群上下文获得知识工具")
	}
	if _, _, err := (&workspaceagent.KnowledgeTools{}).ResolveKnowledgeTools(t.Context(), f.principal, turn); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal("缺少知识服务时假装工具可用")
	}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: f.repo, Lease: f.lease})
	tools, prompt, err := f.worker.SessionToolsForTest(t.Context(), f.principal, tracker, workspaceagent.SessionToolProfileForTest(workspaceagent.TestSessionToolProfile{Prompt: "Platform MCP tools."}))
	if err != nil || len(tools) != 1 || tools[0].Definition().Name != "skymythos_ui_present" || strings.Contains(prompt, "knowledge_document_save_draft") {
		t.Fatal("Cowork 服务配置意外获得个人写工具")
	}
}
