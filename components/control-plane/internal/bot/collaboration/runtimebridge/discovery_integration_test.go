package runtimebridge

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
)

type discoveryConversationAuthorizer struct{}

func (discoveryConversationAuthorizer) AuthorizeRoleAgentConversation(_ context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	if principal.SubjectID != "user-a" || workspaceID != "workspace-a" || conversationID != "conversation-a" {
		return collaboration.ErrForbidden
	}
	return nil
}

type discoveryManagedCapabilities struct{}

func (discoveryManagedCapabilities) ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
	return nil
}

func (discoveryManagedCapabilities) ValidateManagedRoleModel(context.Context, identity.Principal, assetlibrary.ManagedModelRecommendation, string) error {
	return nil
}

func TestHubSearchFallbackUsesPublishedRoleDirectoryAndRetainsRecommendationBoundary(t *testing.T) {
	service, marketplace, principal, assets := newDiscoveryIntegrationService(t)
	for _, query := range []string{"Rust developer", "service mesh sidecar", "network proxy", "Rust", "service mesh"} {
		strict, err := service.Discover(t.Context(), principal, "workspace-a", query)
		if err != nil {
			t.Fatal(err)
		}
		if len(strict) != 0 {
			t.Fatalf("Discover must retain exact search semantics for %q, got %#v", query, strict)
		}
	}

	resolver, err := New(service)
	if err != nil {
		t.Fatal(err)
	}
	search := discoveryTool(t, resolver, principal, "agent_hub_search__v1")
	output, err := search.Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_search__v1", Arguments: json.RawMessage(`{"query":"Rust developer"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Agents      []collaboration.AgentSummary `json:"agents"`
		MatchStatus string                       `json:"matchStatus"`
		Guidance    string                       `json:"guidance"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if result.MatchStatus != "catalog_fallback" || result.Guidance == "" || len(result.Agents) != len(discoveryRoleFixtures) {
		t.Fatalf("fallback result = %s", output)
	}
	returned := map[string]collaboration.AgentSummary{}
	for _, agent := range result.Agents {
		returned[agent.Name] = agent
	}
	for _, fixture := range discoveryRoleFixtures {
		agent, exists := returned[fixture.name]
		if !exists || agent.ReleaseID == "" || agent.LatestVersion != "1.0.0" || agent.Scope != "workspace" {
			t.Fatalf("published role %q missing or unlocked: %#v", fixture.name, agent)
		}
	}
	if _, exists := returned["unreleased-draft"]; exists {
		t.Fatalf("draft leaked through fallback: %s", output)
	}
	if _, exists := returned["workspace-b-only"]; exists {
		t.Fatalf("cross-workspace role leaked through fallback: %s", output)
	}

	recommend := discoveryTool(t, resolver, principal, "agent_hub_recommend__v1")
	developer := returned["fusion-developer"]
	_, err = recommend.Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_recommend__v1",
		Arguments: json.RawMessage(`{"assetId":"` + developer.AssetID + `","releaseVersion":"1.0.0","reason":"实现 Rust sidecar 的最小变更"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Recommendations) != 1 || len(state.Sessions) != 0 {
		t.Fatalf("recommendation state = %#v, %v", state, err)
	}
	recommendation := state.Recommendations[0]
	if recommendation.Source != collaboration.RecommendationByMainAgent || recommendation.Agent.AssetID != assets["fusion-developer"] || recommendation.Agent.ReleaseID != developer.ReleaseID {
		t.Fatalf("recommendation did not freeze the discovered release: %#v", recommendation)
	}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{
		WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID,
		Decision: collaboration.RecommendationConfirmed, ExpectedRevision: recommendation.Revision,
	})
	if err != nil || session == nil || session.Agent.ReleaseID != developer.ReleaseID || session.Status != collaboration.SessionReady {
		t.Fatalf("confirmed session = %#v, %v", session, err)
	}

	if _, err := marketplace.List(t.Context(), principal, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent, WorkspaceID: "workspace-b"}); err == nil {
		t.Fatal("workspace-a principal listed workspace-b assets")
	}
}

func discoveryTool(t *testing.T, resolver *Resolver, principal identity.Principal, name string) agentruntime.RuntimeTool {
	t.Helper()
	tools, _, err := resolver.ResolveTurnTools(t.Context(), principal, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found", name)
	return agentruntime.RuntimeTool{}
}

type discoveryRoleFixture struct {
	name        string
	displayName string
	description string
}

var discoveryRoleFixtures = []discoveryRoleFixture{
	{"fusion-architect", "Fusion 架构师", "负责领域边界、系统设计与技术取舍。"},
	{"fusion-code-reviewer", "Fusion 代码审查员", "独立审查代码正确性、回归风险与权限边界。"},
	{"fusion-data-analyst", "Fusion 数据分析师", "负责指标口径、数据质量检查与可复现分析。"},
	{"fusion-developer", "Fusion 开发工程师", "负责功能实现、缺陷根因修复与工程交付。"},
	{"fusion-experience-tester", "Fusion 产品体验员", "从真实用户视角走查核心任务与交互障碍。"},
	{"fusion-product-manager", "Fusion 产品经理", "负责需求澄清、用户流程、范围取舍与验收标准。"},
	{"fusion-qa-engineer", "Fusion 测试工程师", "负责验收设计、边界验证、回归测试与缺陷报告。"},
}

func newDiscoveryIntegrationService(t *testing.T) (*collaboration.Service, *assetlibrary.Service, identity.Principal, map[string]string) {
	t.Helper()
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	validator := discoveryManagedCapabilities{}
	if err := marketplace.SetAgentCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	if err := marketplace.SetAgentModelRecommendationValidator(validator); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	assets := map[string]string{}
	for _, fixture := range discoveryRoleFixtures {
		assets[fixture.name] = publishDiscoveryRole(t, marketplace, principal, "workspace-a", fixture)
	}
	if _, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "unreleased-draft", DisplayName: "未发布草稿", Content: discoveryManagedContent("未发布草稿", "不能进入可调用目录")}); err != nil {
		t.Fatal(err)
	}
	owner := identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-b"}}
	publishDiscoveryRole(t, marketplace, owner, "workspace-b", discoveryRoleFixture{name: "workspace-b-only", displayName: "Workspace B 专属", description: "不能跨 Workspace 发现"})
	service, err := collaboration.New(collaboration.Config{
		Repository: collaborationtest.NewMemoryRepository(), Marketplace: marketplace, Conversations: discoveryConversationAuthorizer{}, ManagedCapabilities: validator,
		ResolveModelExecutionBinding: func(_ context.Context, _ identity.Principal, _ string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
			return collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: model.GatewayID, Model: model.Model}, nil
		},
		ValidateExecutionBinding: func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, marketplace, principal, assets
}

func publishDiscoveryRole(t *testing.T, marketplace *assetlibrary.Service, principal identity.Principal, workspaceID string, fixture discoveryRoleFixture) string {
	t.Helper()
	created, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindAgent, Name: fixture.name, DisplayName: fixture.displayName, Content: discoveryManagedContent(fixture.displayName, fixture.description)})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	return published.ID
}

func discoveryManagedContent(name, description string) []byte {
	content, err := json.Marshal(map[string]any{
		"agentKind": "fusion_managed_role", "schemaVersion": "v1", "name": name, "description": description,
		"version": "1.0.0", "instructions": "按职责完成受限任务。",
		"defaultModel": map[string]string{"gatewayId": "gateway", "model": "model"},
	})
	if err != nil {
		panic(err)
	}
	return content
}
