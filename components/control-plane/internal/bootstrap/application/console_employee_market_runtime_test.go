package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	capabilityhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
)

// 员工市场把三个作用域合在同一列表；平台助手必须使用相同实体和发现范围。
func TestConsoleEmployeeMarketPromptPreservesDefinitionDiscoveryScope(t *testing.T) {
	t.Parallel()
	for _, required := range []string{"platform_assets_search", "marketplaceAssetPublish", "kind=agent"} {
		if !strings.Contains(consoleAssetOperationsPrompt, required) {
			t.Errorf("员工定义发布指引缺少 %q，不能覆盖三个市场作用域的草稿发现", required)
		}
	}
}

type consoleEmployeeMarketFixture struct {
	operations *consoleAssetOperations
	identities *platformBridgeIdentities
	service    *assetlibrary.Service
	asset      assetlibrary.Asset
	scopes     []string
	gets       int
	writes     int
}

func newConsoleEmployeeMarketFixture(t *testing.T) *consoleEmployeeMarketFixture {
	t.Helper()
	bridge, mux, identities, external := newPlatformBridgeFixture(t)
	actor := identities.users["a"]
	actor.PlatformRole, actor.Roles = iam.PlatformRoleAdmin, []iam.Role{iam.RoleSystemAdmin}
	identities.users["a"] = actor
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	content := json.RawMessage(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"reviewer","description":"Review changes","version":"1.0.0","instructions":"Review changes"}`)
	asset, err := service.Create(t.Context(), actor, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Name: "reviewer", DisplayName: "代码审查官", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	fixture := &consoleEmployeeMarketFixture{operations: &consoleAssetOperations{bridge: bridge, proposals: proposals, assets: service}, identities: identities, service: service, asset: asset}
	handler := capabilityhttp.New(capabilityhttp.Config{Marketplace: service})
	mux.Handle("/api/v1/marketplace/", bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/marketplace/asset-list":
			fixture.scopes = append(fixture.scopes, r.URL.Query().Get("scope"))
		case "/api/v1/marketplace/asset-get":
			fixture.gets++
		default:
			fixture.writes++
		}
		handler.ServeHTTP(w, r)
	})))
	return fixture
}

// 协议替身只控制模型的工具选择；目录、HTTP、权限、草稿读取和提案走真实实现。
func employeeMarketModel(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	t.Helper()
	calls, pending := &atomic.Int32{}, &atomic.Value{}
	pending.Store(json.RawMessage{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := int(calls.Add(1))
		var body json.RawMessage
		if r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected Anthropic request")
			http.Error(w, "bad fixture request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if call > 2 {
			var wire any
			_ = json.Unmarshal(body, &wire)
			pending.Store(employeeMarketProposalOutput(wire))
			_, _ = w.Write([]byte(`{"id":"final","type":"message","role":"assistant","model":"fixture","content":[{"type":"text","text":"已找到公开范围的本人草稿，请在确认卡批准，尚未发布。"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
			return
		}
		var wire any
		_ = json.Unmarshal(body, &wire)
		step := employeeMarketNextStep(t, call, wire)
		var content []map[string]any
		for index, step := range []consoleModelStep{step} {
			content = append(content, map[string]any{"type": "tool_use", "id": fmt.Sprintf("call-%d-%d", call, index), "name": step.tool, "input": json.RawMessage(step.arguments)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("message-%d", call), "type": "message", "role": "assistant", "model": "fixture", "content": content, "stop_reason": "tool_use", "usage": map[string]int{"input_tokens": 3, "output_tokens": 1}})
	}))
	t.Cleanup(server.Close)
	return server, calls, pending
}

// 第二次请求只消费上次搜索的真实结果；资源 ID、scope、version、revision 不注入模型夹具。
func employeeMarketNextStep(t *testing.T, call int, wire any) consoleModelStep {
	t.Helper()
	if call == 1 {
		return consoleModelStep{platformAssetsSearchTool, `{"query":"代码审查官","kind":"agent"}`}
	}
	raw := employeeMarketSearchOutput(wire)
	var result struct {
		assetlibrary.SearchResult
		PublishContract struct {
			Operation struct {
				ID string `json:"operationId"`
			} `json:"operation"`
		} `json:"publishContract"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Assets) != 1 || result.Total != 1 || result.HasMore || result.PublishContract.Operation.ID != "marketplaceAssetPublish" {
		t.Errorf("搜索未提供唯一资源与可用发布合同：%s", raw)
		return consoleModelStep{platformInvokeTool, `{"operationId":"invalid"}`}
	}
	asset := result.Assets[0]
	body := assetlibrary.PublishRequest{AssetID: asset.ID, Scope: asset.Scope, ExpectedRevision: asset.Revision, Version: asset.DraftVersion, Notes: "首次发布审查定义"}
	arguments, err := json.Marshal(map[string]any{"operationId": "marketplaceAssetPublish", "body": body})
	if err != nil {
		t.Error(err)
	}
	return consoleModelStep{platformInvokeTool, string(arguments)}
}

func employeeMarketSearchOutput(value any) json.RawMessage {
	switch node := value.(type) {
	case string:
		var result map[string]json.RawMessage
		if json.Unmarshal([]byte(node), &result) == nil && len(result["assets"]) > 0 && len(result["publishContract"]) > 0 {
			return json.RawMessage(node)
		}
	case []any:
		for _, child := range node {
			if raw := employeeMarketSearchOutput(child); len(raw) > 0 {
				return raw
			}
		}
	case map[string]any:
		for _, child := range node {
			if raw := employeeMarketSearchOutput(child); len(raw) > 0 {
				return raw
			}
		}
	}
	return nil
}

// 从实际模型请求中的 tool_result 取确认回执，不能额外调用工具来补造测试结果。
func employeeMarketProposalOutput(value any) json.RawMessage {
	switch node := value.(type) {
	case string:
		var outcome struct {
			ProposalID string `json:"proposalId"`
			Status     string `json:"status"`
			Executed   bool   `json:"executed"`
		}
		if json.Unmarshal([]byte(node), &outcome) == nil && outcome.ProposalID != "" && outcome.Status == "pending" && !outcome.Executed {
			return json.RawMessage(node)
		}
	case []any:
		for _, child := range node {
			if raw := employeeMarketProposalOutput(child); len(raw) > 0 {
				return raw
			}
		}
	case map[string]any:
		for _, child := range node {
			if raw := employeeMarketProposalOutput(child); len(raw) > 0 {
				return raw
			}
		}
	}
	return nil
}

func TestConsoleEmployeeMarketPublicDraftReachesConfirmationWithinBudget(t *testing.T) {
	t.Parallel()
	fixture := newConsoleEmployeeMarketFixture(t)
	assertEmployeeMarketDraftVisibility(t, fixture)
	actor := fixture.identities.users["a"]
	tools, prompt, err := fixture.operations.ResolveTurnTools(t.Context(), actor, "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	server, modelCalls, pending := employeeMarketModel(t)
	request := consoleRuntimeRequest(server, tools)
	request.SystemPrompt = prompt
	request.Budget.MaxModelCalls = 3
	request.Budget.MaxToolCalls = 2
	request.UserMessage = "帮我发布员工市场里的代码审查官，使用草稿版本，发布说明：首次发布审查定义"
	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Run(t.Context(), request)
	proposal := pending.Load().(json.RawMessage)
	if err != nil || result.Presentation.FailureReason != "" || modelCalls.Load() != 3 || len(proposal) == 0 || result.Usage.ToolCalls != 2 {
		t.Fatalf("reason=%s err=%v modelCalls=%d toolCalls=%d pending=%s", result.Presentation.FailureReason, err, modelCalls.Load(), result.Usage.ToolCalls, proposal)
	}
	if len(fixture.scopes) != 0 || fixture.gets != 0 || fixture.writes != 0 {
		t.Fatalf("scopes=%v gets=%d writes=%d", fixture.scopes, fixture.gets, fixture.writes)
	}
	current, err := fixture.service.Get(t.Context(), actor, fixture.asset.ID)
	if err != nil || current.AuthorUserID != actor.SubjectID || current.Scope != assetlibrary.ScopePublic || current.Draft == nil || len(current.Releases) != 0 || current.Revision != fixture.asset.Revision {
		t.Fatalf("unconfirmed draft mutated: asset=%+v err=%v", current, err)
	}
	assertEmployeeMarketFrozenProposal(t, fixture, proposal)
}

func assertEmployeeMarketDraftVisibility(t *testing.T, fixture *consoleEmployeeMarketFixture) {
	t.Helper()
	for _, test := range []struct {
		user  string
		scope assetlibrary.Scope
		count int
	}{
		{"a", assetlibrary.ScopeWorkspace, 0},
		{"a", assetlibrary.ScopePublic, 1},
		{"b", assetlibrary.ScopePublic, 0},
	} {
		assets, err := fixture.service.List(t.Context(), fixture.identities.users[test.user], assetlibrary.ListRequest{Scope: test.scope, WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent})
		if err != nil || len(assets) != test.count {
			t.Fatalf("user=%s scope=%s assets=%+v err=%v", test.user, test.scope, assets, err)
		}
	}
	_, err := fixture.service.Get(t.Context(), fixture.identities.users["b"], fixture.asset.ID)
	if !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("他人不能读取未发布公开草稿，got %v", err)
	}
}

func assertEmployeeMarketFrozenProposal(t *testing.T, fixture *consoleEmployeeMarketFixture, raw json.RawMessage) {
	t.Helper()
	var outcome struct {
		ProposalID string `json:"proposalId"`
	}
	if json.Unmarshal(raw, &outcome) != nil || outcome.ProposalID == "" {
		t.Fatalf("missing publication proposal: %s", raw)
	}
	proposal, err := fixture.operations.proposals.Get(t.Context(), fixture.identities.users["a"], "workspace-a", outcome.ProposalID)
	if err != nil || proposal.Status != workspaceagent.ProposalPending || proposal.Result != nil {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	var operation workspaceagent.AssetPublishOperation
	var body assetlibrary.PublishRequest
	if json.Unmarshal(proposal.Payload, &operation) != nil || json.Unmarshal(operation.Body, &body) != nil {
		t.Fatal("invalid frozen publication payload")
	}
	if body.AssetID != fixture.asset.ID || body.Scope != assetlibrary.ScopePublic || body.ExpectedRevision != fixture.asset.Revision || body.Version != "1.0.0" || body.Notes != "首次发布审查定义" {
		t.Fatalf("incorrect frozen publication: %+v", body)
	}
}
