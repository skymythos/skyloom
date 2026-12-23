package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func consolePublishFixture(t *testing.T, statuses ...int) (*consoleAssetOperations, *platformBridgeIdentities, *int) {
	t.Helper()
	bridge, mux, identities, external := newPlatformBridgeFixture(t)
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	operations := &consoleAssetOperations{bridge: bridge, proposals: service}
	if err := service.SetAssetPublishExecutor(operations); err != nil {
		t.Fatal(err)
	}
	calls := new(int)
	mux.Handle("POST /api/v1/marketplace/asset-publish", bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.Header().Set("Content-Type", "application/json")
		if len(statuses) > 0 {
			w.WriteHeader(statuses[0])
		}
		_, _ = w.Write([]byte(`{"data":{"id":"employee-definition","scope":"workspace","revision":2}}`))
	})))
	return operations, identities, calls
}

func consoleCall(t *testing.T, tools []agentruntime.RuntimeTool, name string, input any) json.RawMessage {
	t.Helper()
	arguments, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			result, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{Name: name, TurnID: "turn", WorkspaceID: "workspace-a", Arguments: arguments})
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
	}
	t.Fatalf("Assistant has no %s tool", name)
	return nil
}

func prepareConsolePublication(t *testing.T, operations *consoleAssetOperations, identities *platformBridgeIdentities) workspaceagent.ActionProposal {
	t.Helper()
	tools, prompt, err := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	if err != nil || !strings.Contains(prompt, "Environment") {
		t.Fatalf("tools=%v prompt=%s err=%v", tools, prompt, err)
	}
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "marketplaceAssetPublish"})
	raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "marketplaceAssetPublish", "body": map[string]any{"assetId": "employee-definition", "scope": "workspace", "version": "1.0.0", "notes": "first", "expectedRevision": 1}})
	var output struct {
		ProposalID string `json:"proposalId"`
		Executed   bool   `json:"executed"`
	}
	if json.Unmarshal(raw, &output) != nil || output.ProposalID == "" || output.Executed {
		t.Fatalf("not a pending confirmation: %s", raw)
	}
	proposal, err := operations.proposals.Get(t.Context(), identities.users["a"], "workspace-a", output.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	return proposal
}

func TestConsoleAssetToolsSearchAndReadWithoutPublication(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	tools, _, err := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	search := consoleCall(t, tools, platformSearchTool, map[string]any{"query": "marketplace", "limit": 10})
	if !strings.Contains(string(search), `"operations"`) {
		t.Fatalf("search=%s", search)
	}
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "workspaceSettingsGet"})
	read := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "workspaceSettingsGet", "query": map[string]any{"workspaceId": "workspace-a"}})
	// 没有注册此业务 handler，404 回执证明只读请求到达原 HTTP 路由而非创建发布确认。
	if platformBridgeStatus(t, read) != "rejected" || strings.Contains(string(read), "proposalId") || *calls != 0 {
		t.Fatalf("read=%s writes=%d", read, *calls)
	}
}

func TestConsoleAssetToolsRejectInvalidCallsAndRevokedWorkspace(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	session := &consoleAssetToolSession{operations: operations, userID: "a", workspaceID: "workspace-a", turnID: "turn", contracts: map[string]json.RawMessage{}}
	base := agentruntime.RuntimeToolCall{Name: platformSearchTool, TurnID: "turn", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)}
	for _, scenario := range []string{"turn", "workspace", "json", "search-query", "unknown-tool"} {
		t.Run(scenario, func(t *testing.T) {
			call := base
			switch scenario {
			case "turn":
				call.TurnID = "other"
			case "workspace":
				call.WorkspaceID = "workspace-b"
			case "json":
				call.Arguments = json.RawMessage(`{`)
			case "search-query":
				call.Arguments = json.RawMessage(`{"query":{}}`)
			case "unknown-tool":
				call.Name = "delete"
			}
			if _, err := session.ExecuteRuntimeTool(t.Context(), call); err == nil {
				t.Fatal("invalid call accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := session.ExecuteRuntimeTool(ctx, base); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
	actor := identities.users["a"]
	actor.WorkspaceIDs = []string{"workspace-b"}
	identities.users["a"] = actor
	if _, err := session.ExecuteRuntimeTool(t.Context(), base); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked workspace=%v", err)
	}
	if _, _, err := operations.ResolveTurnTools(t.Context(), actor, "workspace-a", "chat", "turn"); !errors.Is(err, workspaceagent.ErrForbidden) || *calls != 0 {
		t.Fatalf("resolve=%v writes=%d", err, *calls)
	}
}

func TestConsoleAssetToolsRejectMalformedContractsAndPublicationInput(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	session := &consoleAssetToolSession{operations: operations, userID: "a", workspaceID: "workspace-a", conversationID: "chat", turnID: "turn", contracts: map[string]json.RawMessage{}}
	for _, contract := range []string{`{`, `{"operation":{}}`, `{"operation":{"readOnly":false}}`} {
		session.contracts["marketplaceAssetPublish"] = json.RawMessage(contract)
		raw, err := session.invoke(t.Context(), platformOperationInput{OperationID: "marketplaceAssetPublish", Query: json.RawMessage(`[]`)})
		if err == nil && platformBridgeStatus(t, raw) != "rejected" {
			t.Fatalf("bad contract/input accepted: %s", raw)
		}
	}
	tools, _, _ := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "marketplaceAssetPublish"})
	for _, tool := range tools {
		if tool.Definition().ProviderName() != platformInvokeTool {
			continue
		}
		_, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{Name: platformInvokeTool, TurnID: "turn", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"operationId":"marketplaceAssetPublish","body":{"assetId":"employee"}}`)})
		if err == nil || *calls != 0 {
			t.Fatalf("invalid schema err=%v writes=%d", err, *calls)
		}
	}
}

// 模型只准备确认；批准走真实目录/Invoker/HTTP 边界，重复批准复用回执。
func TestConsoleAssetPublicationRequiresHumanConfirmationAndReplays(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	proposal := prepareConsolePublication(t, operations, identities)
	repeated := prepareConsolePublication(t, operations, identities)
	if *calls != 0 || repeated.ID != proposal.ID {
		t.Fatalf("unconfirmed calls=%d ids=%s/%s", *calls, proposal.ID, repeated.ID)
	}
	decide := workspaceagent.DecideProposalRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, Decision: workspaceagent.ProposalApprove, IdempotencyKey: "browser-retry"}
	result, err := operations.proposals.Decide(t.Context(), identities.users["a"], decide)
	if err != nil || result.Result == nil {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if platformBridgeStatus(t, result.Result.Receipt) != "completed" || *calls != 1 {
		t.Fatalf("receipt=%s calls=%d", result.Result.Receipt, *calls)
	}
	_, err = operations.proposals.Decide(t.Context(), identities.users["a"], decide)
	if err != nil || *calls != 1 {
		t.Fatalf("repeat calls=%d err=%v", *calls, err)
	}
}

func TestConsoleAssetPublishingCoversResourceContracts(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	common := `"workspaceId":"workspace-a","name":"example","expectedRevision":1,"expectedTagRevision":0,"version":"1.0.0","notes":"first","updateLatest":true`
	cases := map[string]string{
		"marketplaceAssetPublish":     `{"assetId":"employee-definition","scope":"workspace","version":"1.0.0","notes":"first","expectedRevision":1}`,
		"marketplaceAssetPromote":     `{"assetId":"skill-definition","fromScope":"workspace","targetScope":"public","version":"1.0.0","notes":"first","expectedRevision":1}`,
		"flowPublish":                 `{` + common + `}`,
		"worknodePublish":             `{` + common + `}`,
		"capabilitySkillDraftPublish": `{"workspaceId":"workspace-a","capabilityId":"skill","expectedRevision":1}`,
		"capabilityPublish":           `{"scope":"workspace_private","kind":"mcp","name":"example","version":"1.0.0","expectedRevision":1,"expectedTagRevision":0,"updateLatest":true}`,
		"environmentConfigPublish":    `{"artifactKind":"mcp","artifactId":"mcp","artifactVersion":"1.0.0","version":"1.0.0","expectedRevision":1}`,
		"coworkDefinitionPublish":     `{"workspaceId":"workspace-a","definitionId":"automation","expectedRevision":1}`,
	}
	for id, body := range cases {
		t.Run(id, func(t *testing.T) {
			tools, _, err := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
			if err != nil {
				t.Fatal(err)
			}
			consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": id})
			raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": id, "body": json.RawMessage(body)})
			if !strings.Contains(string(raw), `"proposalId"`) || *calls != 0 {
				t.Fatalf("publication unsupported or executed before confirmation: %s calls=%d", raw, *calls)
			}
		})
	}
}

func TestConsoleAssetPublicationKeepsRejectedAcceptedAndUnknownReceipts(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]string{403: "rejected", 409: "rejected", 500: "unknown", 202: "completed"} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			operations, identities, calls := consolePublishFixture(t, status)
			proposal := prepareConsolePublication(t, operations, identities)
			request := workspaceagent.DecideProposalRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, ExpectedRevision: 1, Decision: workspaceagent.ProposalApprove, IdempotencyKey: "browser"}
			result, err := operations.proposals.Decide(t.Context(), identities.users["a"], request)
			if err != nil || result.Result == nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if platformBridgeStatus(t, result.Result.Receipt) != want {
				t.Fatalf("receipt=%s", result.Result.Receipt)
			}
			_, err = operations.proposals.Decide(t.Context(), identities.users["a"], request)
			if err != nil || *calls != 1 {
				t.Fatalf("repeat err=%v calls=%d", err, *calls)
			}
		})
	}
}

func TestConsoleAssetOperationsRejectUndescribedAndNonPublishWrites(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	tools, _, _ := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "marketplaceAssetPublish"})
	if platformBridgeStatus(t, raw) != "rejected" {
		t.Fatalf("undescribed=%s", raw)
	}
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "memoryDistillationSave"})
	raw = consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "memoryDistillationSave"})
	if platformBridgeStatus(t, raw) != "rejected" || *calls != 0 {
		t.Fatalf("non-publish=%s calls=%d", raw, *calls)
	}
}

func TestConsoleAssetPublishRejectsChangedContractExpiredAndWrongUser(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"expired", "changed-contract", "wrong-user", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			operations, identities, calls := consolePublishFixture(t)
			proposal := prepareConsolePublication(t, operations, identities)
			var payload workspaceagent.AssetPublishOperation
			_ = json.Unmarshal(proposal.Payload, &payload)
			actor := identities.users["a"]
			switch scenario {
			case "expired":
				payload.ExpiresAt = time.Now().Add(-time.Minute)
			case "changed-contract":
				payload.ContractDigest = "changed"
			case "wrong-user":
				actor = identities.users["b"]
			case "revoked":
				delete(identities.users, "a")
			}
			raw, _ := json.Marshal(payload)
			result, err := operations.Execute(t.Context(), workspaceagent.ActionExecutionRequest{ProposalID: proposal.ID, WorkspaceID: "workspace-a", UserID: "a", Principal: actor, Kind: workspaceagent.ActionAssetPublish, Payload: raw, IdempotencyKey: "stable"})
			if err == nil || *calls != 0 {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, *calls)
			}
		})
	}
}
