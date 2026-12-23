package runtimebridge

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type fakeService struct {
	discover   func(context.Context, identity.Principal, string, string) ([]collaboration.AgentSummary, error)
	recommend  collaboration.RecommendRequest
	recommends []collaboration.RecommendRequest
	delegate   collaboration.InvocationRequest
	list       func(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error)
}

func (service *fakeService) Discover(ctx context.Context, principal identity.Principal, workspace, query string) ([]collaboration.AgentSummary, error) {
	if service.discover != nil {
		return service.discover(ctx, principal, workspace, query)
	}
	return []collaboration.AgentSummary{{AssetID: "agent-a", Name: "reviewer", DisplayName: "Reviewer", Scope: "public", LatestVersion: "1.0.0", ReleaseID: "release-a", Description: "Review APIs", SkillNames: []string{"Review"}, Streaming: true}}, nil
}

func (service *fakeService) RecommendByMainAgent(_ context.Context, _ identity.Principal, request collaboration.RecommendRequest) (collaboration.Recommendation, error) {
	service.recommend = request
	service.recommends = append(service.recommends, request)
	return collaboration.Recommendation{ID: "recommendation-" + request.AssetID, Status: collaboration.RecommendationPending, Agent: collaboration.AgentLock{DisplayName: "Reviewer", ReleaseVersion: "1.0.0"}}, nil
}

func TestResolverPreparesMultipleIndependentRecommendationsInOneTurn(t *testing.T) {
	service := &fakeService{}
	resolver, _ := New(service)
	tools, _, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	var recommend agentruntime.RuntimeTool
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "agent_hub_recommend__v1" {
			recommend = tool
		}
	}
	for _, arguments := range []string{
		`{"assetId":"developer","reason":"Implement the bounded change"}`,
		`{"assetId":"reviewer","reason":"Review the resulting diff"}`,
	} {
		output, executeErr := recommend.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_recommend__v1", Arguments: json.RawMessage(arguments)})
		if executeErr != nil {
			t.Fatal(executeErr)
		}
		var value map[string]any
		if json.Unmarshal(output, &value) != nil || value["status"] != "pending" || value["requiresUserConfirmation"] != true {
			t.Fatalf("recommendation output = %s", output)
		}
	}
	if len(service.recommends) != 2 || service.recommends[0].IdempotencyKey == service.recommends[1].IdempotencyKey {
		t.Fatalf("recommendations = %#v", service.recommends)
	}
	for _, request := range service.recommends {
		if request.ConversationID != "conversation-a" || request.TurnID != "turn-a" {
			t.Fatalf("recommendation lost trusted turn binding: %#v", request)
		}
	}
}

func (service *fakeService) Delegate(_ context.Context, _ identity.Principal, request collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	service.delegate = request
	return collaboration.InvocationResult{InvocationID: request.InvocationID, SessionID: request.SessionID, Status: collaboration.SessionReady, Text: "done"}, nil
}

func (service *fakeService) Poll(_ context.Context, _ identity.Principal, request collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	service.delegate = request
	return collaboration.InvocationResult{InvocationID: request.InvocationID, SessionID: request.SessionID, Status: collaboration.SessionWorking, Text: ""}, nil
}

func TestResolverExposesSearchRecommendAndConfirmedDelegateOnly(t *testing.T) {
	service := &fakeService{}
	resolver, err := New(service)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	tools, prompt, err := resolver.ResolveTurnTools(t.Context(), principal, "workspace-a", "conversation-a", "turn-a")
	if err != nil || len(tools) != 5 || prompt != SystemPrompt {
		t.Fatalf("tools=%d prompt=%q err=%v", len(tools), prompt, err)
	}
	for _, required := range []string{"prompt as the task entrypoint", "Complete simple tasks directly", "all useful recommendations in the same turn", "concrete bounded assignment", "one consolidated confirmation", "Confirmation is trusted only when role_agent_members returns", "do not claim work started before a delegate call succeeds", "platform persists its receipt", "automatically starts or resumes", "input_required is not completion", "skymythos_ask_user"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("collaboration prompt does not contain %q: %s", required, prompt)
		}
	}
	byName := map[string]agentruntime.RuntimeTool{}
	for _, tool := range tools {
		byName[tool.Definition().ProviderName()] = tool
	}
	output, err := byName["agent_hub_recommend__v1"].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_recommend__v1", Arguments: json.RawMessage(`{"assetId":"agent-a","reason":"Need API expertise"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var recommendation map[string]any
	_ = json.Unmarshal(output, &recommendation)
	if recommendation["status"] != "pending" || recommendation["requiresUserConfirmation"] != true || service.recommend.ConversationID != "conversation-a" || service.recommend.TurnID != "turn-a" || service.recommend.IdempotencyKey == "" {
		t.Fatalf("output=%#v request=%#v", recommendation, service.recommend)
	}

	_, err = byName["role_agent_delegate__v1"].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "role_agent_delegate__v1", Arguments: json.RawMessage(`{"sessionId":"session-a","instruction":"Review the diff"}`)})
	if err != nil || service.delegate.SessionID != "session-a" || service.delegate.InvocationID == "" {
		t.Fatalf("delegate=%#v err=%v", service.delegate, err)
	}
}

func TestRecommendationCannotClaimUserConfirmation(t *testing.T) {
	service := &fakeService{}
	resolver, _ := New(service)
	tools, _, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() != "agent_hub_recommend__v1" {
			continue
		}
		_, err = tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_recommend__v1", Arguments: json.RawMessage(`{"assetId":"agent-a","reason":"Need API expertise","userConfirmed":true}`)})
		if err == nil {
			t.Fatal("model-supplied confirmation was accepted")
		}
		if service.recommend.AssetID != "" {
			t.Fatalf("recommendation reached service despite untrusted confirmation: %#v", service.recommend)
		}
		return
	}
	t.Fatal("recommend tool not found")
}

func TestResolverRejectsModelWorkspaceOverride(t *testing.T) {
	resolver, _ := New(&fakeService{})
	tools, _, _ := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	_, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: tools[0].Definition().ProviderName(), Arguments: json.RawMessage(`{"query":"api","workspaceId":"workspace-b"}`)})
	if err == nil {
		t.Fatal("model Workspace override was accepted")
	}
}

func TestManagedStatusIsBoundToCurrentConversation(t *testing.T) {
	service := &fakeService{}
	resolver, _ := New(service)
	tools, _, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	var status agentruntime.RuntimeTool
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "role_agent_status__v1" {
			status = tool
		}
	}
	out, err := status.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "role_agent_status__v1", Arguments: json.RawMessage(`{"sessionId":"session-a","invocationId":"invocation-a"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if service.delegate.WorkspaceID != "workspace-a" || service.delegate.ConversationID != "conversation-a" || service.delegate.InvocationID != "invocation-a" {
		t.Fatalf("lost binding: %#v", service.delegate)
	}
	var value map[string]any
	if json.Unmarshal(out, &value) != nil || value["status"] != "working" {
		t.Fatalf("wrong status: %s", out)
	}
	_, err = status.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "role_agent_status__v1", Arguments: json.RawMessage(`{"sessionId":"session-a","invocationId":"invocation-a","conversationId":"other"}`)})
	if err == nil {
		t.Fatal("model conversation override accepted")
	}
}

func TestHubSearchFallsBackToVisibleRolesWithoutClaimingKeywordMatch(t *testing.T) {
	for _, query := range []string{"Rust developer", "service mesh sidecar", "network proxy", "Rust", "service mesh"} {
		t.Run(query, func(t *testing.T) {
			var queries []string
			service := &fakeService{discover: func(_ context.Context, p identity.Principal, ws, q string) ([]collaboration.AgentSummary, error) {
				if p.SubjectID != "user-a" || ws != "workspace-a" {
					t.Fatal("检索丢失身份或 Workspace 边界")
				}
				queries = append(queries, q)
				if q != "" {
					return []collaboration.AgentSummary{}, nil
				}
				return []collaboration.AgentSummary{{AssetID: "developer", Name: "fusion-developer", DisplayName: "开发", Scope: "workspace", ExecutionKind: "fusion_managed_role", LatestVersion: "1.0.0", ReleaseID: "release-developer", SkillNames: []string{}}}, nil
			}}
			out, err := executeHubSearch(t, service, query)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Agents      []collaboration.AgentSummary `json:"agents"`
				MatchStatus string                       `json:"matchStatus"`
				Guidance    string                       `json:"guidance"`
			}
			if json.Unmarshal(out, &got) != nil || len(got.Agents) != 1 || got.Agents[0].AssetID != "developer" || got.MatchStatus != "catalog_fallback" || got.Guidance == "" {
				t.Fatalf("通用开发角色未作为候选返回: %s", out)
			}
			if !reflect.DeepEqual(queries, []string{query, ""}) {
				t.Fatalf("没有读取授权目录: %v", queries)
			}
		})
	}
}

func TestHubSearchDoesNotHideDiscoveryErrorsOrBroadenMatches(t *testing.T) {
	sentinel := errors.New("目录暂不可用")
	for _, tc := range []struct {
		name, query string
		failAt      int
		wantStatus  string
		wantCalls   int
	}{
		{"查询失败", "Rust", 1, "", 1}, {"目录失败", "Rust", 2, "", 2}, {"空目录", "", 0, "empty", 1}, {"无可用发布", "Rust", 0, "empty", 2}, {"匹配成功", "开发", 0, "matched", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			service := &fakeService{discover: func(context.Context, identity.Principal, string, string) ([]collaboration.AgentSummary, error) {
				calls++
				if calls == tc.failAt {
					return nil, sentinel
				}
				if tc.query == "开发" {
					return []collaboration.AgentSummary{{AssetID: "developer", Name: "developer", DisplayName: "开发", Scope: "workspace", ExecutionKind: "fusion_managed_role", LatestVersion: "1.0.0", ReleaseID: "release", SkillNames: []string{}}}, nil
				}
				return nil, nil
			}}
			out, err := executeHubSearch(t, service, tc.query)
			if tc.failAt > 0 {
				if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
					t.Fatalf("检索错误被吞掉: %s %v", out, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					MatchStatus string                       `json:"matchStatus"`
					Agents      []collaboration.AgentSummary `json:"agents"`
				}
				if json.Unmarshal(out, &got) != nil || got.MatchStatus != tc.wantStatus || got.Agents == nil {
					t.Fatalf("目录状态错误: %s", out)
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("调用次数=%d", calls)
			}
		})
	}
}

type contractLed struct {
	version      TurnContract
	workspaceID  string
	conversation string
	turnID       string
	arguments    json.RawMessage
}

func (led *contractLed) SearchLed(context.Context, identity.Principal, string, string, string) (json.RawMessage, error) {
	return json.RawMessage(`{"agents":[{"assetId":"developer","releaseId":"rel-1","latestVersion":"1","scope":"public","description":"Build","skillNames":[],"streaming":true}],"employees":[{"employeeId":"employee-a","displayName":"Reviewer","readiness":"ready"}]}`), nil
}

func (led *contractLed) EnsureLedMember(_ context.Context, _ identity.Principal, workspaceID, conversationID, turnID string, raw json.RawMessage) (json.RawMessage, error) {
	led.workspaceID, led.conversation, led.turnID, led.arguments = workspaceID, conversationID, turnID, append(json.RawMessage(nil), raw...)
	return json.RawMessage(`{"commandId":"ensure-1","agentId":"developer","releaseId":"rel-1","state":"joined"}`), nil
}

func (led *contractLed) DelegateLed(context.Context, identity.Principal, string, string, string, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"status":"admitted"}`), nil
}

func (led *contractLed) TurnContract(context.Context, identity.Principal, string, string, string) (TurnContract, error) {
	return led.version, nil
}

type ledWithoutContract struct{}

func (ledWithoutContract) SearchLed(context.Context, identity.Principal, string, string, string) (json.RawMessage, error) {
	return nil, errors.New("fusion search must stay unwired")
}
func (ledWithoutContract) EnsureLedMember(context.Context, identity.Principal, string, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("fusion join must stay unwired")
}
func (ledWithoutContract) DelegateLed(context.Context, identity.Principal, string, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("fusion delegate must stay unwired")
}

func TestFusionContractExecutesAutomaticJoinInsteadOfPendingRecommendation(t *testing.T) {
	service := &fakeService{}
	led := &contractLed{version: TurnContractFusion}
	resolver, err := New(service)
	if err != nil {
		t.Fatal(err)
	}
	resolver.AttachLed(led)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	tools, prompt, err := resolver.ResolveTurnTools(t.Context(), principal, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "agent_hub_recommend") || strings.Contains(prompt, "recommendation never adds") || strings.Contains(prompt, "one consolidated confirmation") {
		t.Fatalf("fusion prompt still teaches the confirmation path: %s", prompt)
	}
	if strings.Contains(prompt, "个人 MCP") || !strings.Contains(prompt, "本人对当前工作区可用 Lark MCP 的连接授权") {
		t.Fatalf("fusion prompt must distinguish the workspace MCP from user authorization: %s", prompt)
	}
	for _, required := range []string{"skymythos_role_search", "skymythos_role_ensure_member", "skymythos_role_delegate", "不逐个请求确认"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("fusion prompt missing %q", required)
		}
	}
	var ensure agentruntime.RuntimeTool
	found := false
	for _, tool := range tools {
		name := tool.Definition().ProviderName()
		if name == "agent_hub_recommend__v1" || name == "role_agent_delegate__v1" {
			t.Fatalf("legacy tool remained on the fusion contract: %s", name)
		}
		if name == "skymythos_role_ensure_member__v1" {
			ensure = tool
			found = true
		}
	}
	if !found {
		t.Fatal("automatic join tool was not bound")
	}
	if strings.Contains(string(ensure.Definition().InputSchema), `"anyOf"`) {
		t.Fatal("native Claude requires an object tool schema without root-level anyOf")
	}
	output, err := ensure.Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "skymythos_role_ensure_member__v1",
		Arguments: json.RawMessage(`{"agentId":"developer"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != `{"commandId":"ensure-1","agentId":"developer","releaseId":"rel-1","state":"joined"}` || led.workspaceID != "workspace-a" || led.conversation != "conversation-a" || led.turnID != "turn-a" || !strings.Contains(string(led.arguments), `"agentId":"developer"`) {
		t.Fatalf("join call = workspace %s conversation %s turn %s args %s output %s", led.workspaceID, led.conversation, led.turnID, led.arguments, output)
	}
	if _, err := ensure.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a",
		Name: "skymythos_role_ensure_member__v1", Arguments: json.RawMessage(`{"employeeId":"employee-a"}`)}); err != nil {
		t.Fatalf("employee-only enrollment did not pass tool schema: %v", err)
	}
	if service.recommend.AssetID != "" {
		t.Fatalf("automatic join created a pending recommendation: %#v", service.recommend)
	}
}

func TestLegacyContractStillCreatesPendingRecommendation(t *testing.T) {
	service := &fakeService{}
	led := &contractLed{version: TurnContractLegacy}
	resolver, _ := New(service)
	resolver.AttachLed(led)
	tools, prompt, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	if prompt != SystemPrompt || !strings.Contains(prompt, "recommendation never adds") {
		t.Fatalf("legacy prompt changed: %s", prompt)
	}
	var recommend agentruntime.RuntimeTool
	found := false
	for _, tool := range tools {
		name := tool.Definition().ProviderName()
		if strings.HasPrefix(name, "fusion_role_") {
			t.Fatalf("fusion tool leaked onto the legacy contract: %s", name)
		}
		if name == "agent_hub_recommend__v1" {
			recommend = tool
			found = true
		}
	}
	if !found {
		t.Fatal("legacy recommendation tool was not bound")
	}
	output, err := recommend.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_recommend__v1", Arguments: json.RawMessage(`{"assetId":"agent-a","reason":"Need API expertise"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if json.Unmarshal(output, &value) != nil || value["status"] != "pending" || value["requiresUserConfirmation"] != true || service.recommend.ConversationID != "conversation-a" || service.recommend.TurnID != "turn-a" {
		t.Fatalf("pending recommendation = %s request=%#v", output, service.recommend)
	}
	if led.turnID != "" {
		t.Fatalf("legacy recommendation called automatic join: %#v", led)
	}
}

func TestAttachedLedWithoutContractKeepsTheConfirmationCatalog(t *testing.T) {
	resolver, _ := New(&fakeService{})
	resolver.AttachLed(ledWithoutContract{})
	tools, prompt, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil || prompt != SystemPrompt {
		t.Fatalf("prompt=%q err=%v", prompt, err)
	}
	for _, tool := range tools {
		if strings.HasPrefix(tool.Definition().ProviderName(), "fusion_role_") {
			t.Fatalf("unversioned led exposed %s", tool.Definition().ProviderName())
		}
	}
}

func executeHubSearch(t *testing.T, service *fakeService, query string) (json.RawMessage, error) {
	t.Helper()
	resolver, _ := New(service)
	tools, _, err := resolver.ResolveTurnTools(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"query": query})
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "agent_hub_search__v1" {
			out, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "agent_hub_search__v1", Arguments: args})
			if err == nil {
				var value any
				if json.Unmarshal(out, &value) != nil || !tool.ValidateOutput(value) {
					t.Fatalf("检索结果不符合 MCP 输出合同: %s", out)
				}
			}
			return out, err
		}
	}
	t.Fatal("缺少检索工具")
	return nil, nil
}

func (service *fakeService) List(ctx context.Context, p identity.Principal, ws, conv string) (collaboration.ConversationState, error) {
	if service.list == nil {
		return collaboration.ConversationState{}, collaboration.ErrAgentUnavailable
	}
	return service.list(ctx, p, ws, conv)
}

func TestFusionContractListsScopedMembersWithStableSessionIDs(t *testing.T) {
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	session := collaboration.Session{ID: "session-a", UserID: p.SubjectID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", Status: collaboration.SessionReady,
		Agent: collaboration.AgentLock{AssetID: "employee-a", IdentitySource: "employee", DisplayName: "实际员工", ReleaseID: "snapshot", ReleaseDigest: "digest", ExecutionKind: assetlibrary.AgentExecutionManagedRole}}
	foreign, left, external := session, session, session
	foreign.ID, foreign.ConversationID = "foreign", "conversation-b"
	left.ID, left.Status = "left", collaboration.SessionLeft
	external.ID, external.Agent.ExecutionKind = "external", ""
	temporary := session
	temporary.ID, temporary.Agent.IdentitySource, temporary.Agent.AssetID = "temporary", "temporary", ""
	service := &fakeService{list: func(_ context.Context, principal identity.Principal, ws, conv string) (collaboration.ConversationState, error) {
		if principal.SubjectID != p.SubjectID || ws != "workspace-a" || conv != "conversation-a" {
			t.Fatalf("list lost trusted scope: %v %s %s", principal, ws, conv)
		}
		return collaboration.ConversationState{Sessions: []collaboration.Session{session, foreign, left, external, temporary}}, nil
	}}
	resolver, err := New(service)
	if err != nil {
		t.Fatal(err)
	}
	resolver.AttachLed(&contractLed{version: TurnContractFusion})
	tools, prompt, err := resolver.ResolveTurnTools(t.Context(), p, "workspace-a", "conversation-a", "turn-a")
	if err != nil || !strings.Contains(prompt, "skymythos_role_members") {
		t.Fatalf("resolve Fusion contract: %v", err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() != "skymythos_role_members__v1" {
			continue
		}
		call := agentruntime.RuntimeToolCall{Name: "skymythos_role_members__v1", TurnID: "turn-a", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)}
		raw, err := tool.Execute(t.Context(), call)
		var got map[string]any
		if err != nil || json.Unmarshal(raw, &got) != nil || !tool.ValidateOutput(got) {
			t.Fatalf("members did not satisfy runtime schema: %s %v", raw, err)
		}
		want := `{"members":[{"displayName":"实际员工","employeeId":"employee-a","sessionId":"session-a","status":"ready"}]}`
		if string(raw) != want {
			t.Fatalf("members = %s, want %s", raw, want)
		}
		call.Arguments = json.RawMessage(`{"conversationId":"conversation-b"}`)
		if _, err := tool.Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("model replaced tool scope: %v", err)
		}
		return
	}
	t.Fatal("Fusion role members tool missing")
}

func TestFusionContractSearchOutputAcceptsActualCatalogFields(t *testing.T) {
	resolver, err := New(&fakeService{})
	if err != nil {
		t.Fatal(err)
	}
	resolver.AttachLed(&contractLed{version: TurnContractFusion})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	tools, _, err := resolver.ResolveTurnTools(t.Context(), p, "workspace-a", "conversation-a", "turn-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		name := tool.Definition().ProviderName()
		if name != "skymythos_role_search__v1" {
			continue
		}
		raw, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{Name: name, TurnID: "turn-a", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)})
		var value map[string]any
		if err != nil || json.Unmarshal(raw, &value) != nil || !tool.ValidateOutput(value) {
			t.Fatalf("search output not accepted: %s %v", raw, err)
		}
		return
	}
	t.Fatal("Fusion search tool missing")
}
