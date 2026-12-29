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
	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type nativeOperationsProbe struct {
	*platformOperationBridge
	expired, contractChanged bool
	invokes                  int
	requests                 []string
}

func (p *nativeOperationsProbe) PrepareAssistantOperation(ctx context.Context, user, id string, query map[string]any, body json.RawMessage) (*botchannel.AssistantPreparedOperation, error) {
	prepared, err := p.platformOperationBridge.PrepareAssistantOperation(ctx, user, id, query, body)
	if prepared != nil {
		if p.expired {
			prepared.ExpiresAt = time.Now().Add(-time.Second)
		}
		if p.contractChanged {
			prepared.ContractDigest = "changed-contract"
		}
	}
	return prepared, err
}
func (p *nativeOperationsProbe) Invoke(ctx context.Context, user, request, id string, query map[string]any, body json.RawMessage) (json.RawMessage, error) {
	p.invokes++
	p.requests = append(p.requests, request)
	return p.platformOperationBridge.Invoke(ctx, user, request, id, query, body)
}

type nativeToolsFixture struct {
	mux              *http.ServeMux
	identity         *iam.Service
	principal        iam.Principal
	principals       *assistantPrincipalFixture
	operations       *nativeOperationsProbe
	tools            []agentruntime.RuntimeTool
	ask              agentruntime.RuntimeTool
	calls            int
	questionIDs      []string
	action, decision string
	beforeAnswer     func(context.Context)
}

func newNativeToolsFixture(t *testing.T) *nativeToolsFixture {
	t.Helper()
	identity, p := newLarkBackendIdentity(t)
	_, bridge, mux := newIdentityAssistantBackend(t, identity, &platformAssistantRuntimeFixture{})
	handler := bridge.Authenticator(&platformBridgeExternalAuth{}).Middleware(httpidentity.New(httpidentity.Config{PersonalInstructions: identity}))
	mux.Handle("POST /api/v1/account/ai-instructions-save", handler)
	mux.Handle("GET /api/v1/account/ai-instructions-get", handler)
	f := &nativeToolsFixture{mux: mux, identity: identity, principal: p, principals: &assistantPrincipalFixture{principal: p}, operations: &nativeOperationsProbe{platformOperationBridge: bridge}, action: "accept", decision: "confirm"}
	ask, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Name: "skymythos_ask_user", Description: "Persist a native confirmation and wait for the human answer.", Version: "v1", Kind: agentruntime.RuntimeToolCommand, Scope: agentruntime.RuntimeToolScopeIdentity, InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Hour, MaxOutputBytes: 64 << 10, Interaction: agentruntime.RuntimeInteractionUserQuestion}}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		f.calls++
		f.questionIDs = append(f.questionIDs, call.SourceCallID)
		if call.Name != agentruntime.NativeAskUserTool || call.TurnID != "durable-native-turn" || call.WorkspaceID != p.WorkspaceIDs[0] {
			t.Fatalf("ask scope=%#v", call)
		}
		var input struct {
			Message string
			Schema  json.RawMessage
		}
		if json.Unmarshal(call.Arguments, &input) != nil || userquestionv1.ValidateSchema(input.Schema) != nil || !strings.Contains(input.Message, "确认") {
			t.Fatalf("ask input=%s", call.Arguments)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("confirmation missing frozen expiry")
		}
		if f.beforeAnswer != nil {
			f.beforeAnswer(ctx)
		}
		return json.Marshal(map[string]any{"action": f.action, "answers": map[string]string{"decision": f.decision}})
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.ask = ask[0]
	f.resolve(t)
	return f
}
func (f *nativeToolsFixture) resolve(t *testing.T) {
	t.Helper()
	resolver := newNativePlatformOperationTools(nil, f.principals, f.operations).(*nativePlatformOperationTools)
	tools, prompt, err := resolver.ResolveNativeTurnTools(t.Context(), f.principal, f.principal.WorkspaceIDs[0], "conversation", "durable-native-turn", f.ask)
	if err != nil || len(tools) != 5 || !strings.Contains(prompt, "platform_operation_describe") {
		t.Fatalf("tools=%d prompt=%q error=%v", len(tools), prompt, err)
	}
	assertNoRuntimeTool(t, tools, "system_skill_read__v1")
	if tools[2].Definition().Interaction != agentruntime.RuntimeInteractionUserQuestion {
		t.Fatal("invoke must use human question MCP lifecycle")
	}
	f.tools = tools
}
func (f *nativeToolsFixture) call(t *testing.T, index int, args string) (json.RawMessage, error) {
	t.Helper()
	return f.tools[index].Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "durable-native-turn", Name: f.tools[index].Definition().ProviderName(), SourceCallID: "untrusted-model-call", Arguments: json.RawMessage(args)})
}
func (f *nativeToolsFixture) describeWrite(t *testing.T) {
	t.Helper()
	if _, err := f.call(t, 1, `{"operationId":"personalInstructionsSave"}`); err != nil {
		t.Fatal(err)
	}
}

const nativeWriteInput = `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"个人原生助手","expectedRevision":0}}`

func TestNativePlatformToolsConfirmRealWriteAndStableRetry(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	if _, err := f.call(t, 0, `{"query":"personal instructions","limit":3}`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(t, 2, nativeWriteInput); !errors.Is(err, agentruntime.ErrRuntimeToolContractRequired) || f.calls != 0 || f.operations.invokes != 0 {
		t.Fatalf("undescribed invoke error=%v", err)
	}
	f.describeWrite(t)
	f.beforeAnswer = func(ctx context.Context) {
		before, err := f.identity.GetPersonalInstructions(ctx, f.principal)
		if err != nil || before.Revision != 0 || f.operations.invokes != 0 {
			t.Fatalf("write before confirmation: %#v %v", before, err)
		}
	}
	output, err := f.call(t, 2, nativeWriteInput)
	if err != nil || f.calls != 1 || f.operations.invokes != 1 || !json.Valid(output) {
		t.Fatalf("output=%s calls=%d invokes=%d error=%v", output, f.calls, f.operations.invokes, err)
	}
	f.beforeAnswer = nil
	again, err := f.call(t, 2, nativeWriteInput)
	if err != nil || string(again) != string(output) || f.calls != 1 || f.operations.invokes != 1 {
		t.Fatalf("repeat output=%s error=%v", again, err)
	}
	if _, err = f.call(t, 2, strings.Replace(nativeWriteInput, "个人原生助手", "changed", 1)); err == nil || f.operations.invokes != 1 {
		t.Fatalf("changed args error=%v", err)
	}
	// 重建 MCP 工具必须重新确认，但业务请求沿用真实 Turn ID，原 handler 幂等回执不重写。
	f.resolve(t)
	f.describeWrite(t)
	if _, err = f.call(t, 2, nativeWriteInput); err != nil {
		t.Fatal(err)
	}
	stored, err := f.identity.GetPersonalInstructions(t.Context(), f.principal)
	if err != nil || stored.Revision != 1 || stored.Text != "个人原生助手" || f.calls != 2 || f.questionIDs[0] == f.questionIDs[1] {
		t.Fatalf("stored=%#v calls=%d questions=%v error=%v", stored, f.calls, f.questionIDs, err)
	}
	for _, request := range f.operations.requests {
		if request != "durable-native-turn" {
			t.Fatalf("model controlled request ID %q", request)
		}
	}
}

func TestNativePlatformToolsRejectUnapprovedOrChangedAuthority(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		setup     func(*nativeToolsFixture)
		wantError bool
	}{
		{"decline", func(f *nativeToolsFixture) { f.action = "decline" }, false},
		{"cancel", func(f *nativeToolsFixture) { f.action = "cancel" }, false},
		{"explicit-cancel-answer", func(f *nativeToolsFixture) { f.decision = "cancel" }, false},
		{"already-expired", func(f *nativeToolsFixture) { f.operations.expired = true }, true},
		{"revoked-while-waiting", func(f *nativeToolsFixture) {
			f.beforeAnswer = func(context.Context) { f.principals.principal.Status = "disabled" }
		}, true},
		{"contract-changed-while-waiting", func(f *nativeToolsFixture) {
			f.beforeAnswer = func(context.Context) { f.operations.contractChanged = true }
		}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newNativeToolsFixture(t)
			f.describeWrite(t)
			test.setup(f)
			output, err := f.call(t, 2, nativeWriteInput)
			if (err != nil) != test.wantError || f.operations.invokes != 0 {
				t.Fatalf("output=%s error=%v invokes=%d", output, err, f.operations.invokes)
			}
			if !test.wantError {
				var result struct {
					Result struct{ Status string } `json:"result"`
				}
				if json.Unmarshal(output, &result) != nil || result.Result.Status != "cancelled" {
					t.Fatalf("cancellation is not terminal: %s", output)
				}
				again, err := f.call(t, 2, nativeWriteInput)
				if err != nil || string(again) != string(output) || f.calls != 1 || f.operations.invokes != 0 {
					t.Fatalf("cancelled operation retried: %s %v calls=%d", again, err, f.calls)
				}
			}
			stored, _ := f.identity.GetPersonalInstructions(t.Context(), f.principal)
			if stored.Revision != 0 {
				t.Fatalf("unauthorized write=%#v", stored)
			}
		})
	}
}

func TestNativePlatformToolsRequireFreshContractBeforeWriteOrAuthorization(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"personalInstructionsSave", "enterpriseContentGrantBegin"} {
		t.Run(id, func(t *testing.T) {
			f := newNativeToolsFixture(t)
			input := `{"operationId":"` + id + `"}`
			for range 2 {
				if _, err := f.call(t, 2, input); !errors.Is(err, agentruntime.ErrRuntimeToolContractRequired) {
					t.Fatalf("missing contract has no recovery identity: %v", err)
				}
			}
			if f.calls != 0 || f.operations.invokes != 0 {
				t.Fatal("undescribed mutating/auth operation prompted or called business API")
			}
		})
	}
	// 纯只读查询即使本轮未先显式 describe（含跨轮重建后），也会自动补读合同并放行真实只读接口。
	f := newNativeToolsFixture(t)
	input := `{"operationId":"personalInstructionsGet"}`
	if output, err := f.call(t, 2, input); err != nil || !strings.Contains(string(output), "revision") || f.operations.invokes != 1 || f.calls != 0 {
		t.Fatalf("read-only invoke failed without prior describe: %s %v", output, err)
	}
	f.resolve(t) // 模拟下一轮重新装配。
	if output, err := f.call(t, 2, input); err != nil || !strings.Contains(string(output), "revision") || f.operations.invokes != 2 || f.calls != 0 {
		t.Fatalf("read-only invoke failed across turns: %s %v", output, err)
	}
}

func TestNativePlatformToolsScopeAndReadOnlyUseOriginalHandler(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	for _, call := range []agentruntime.RuntimeToolCall{
		{WorkspaceID: "other", TurnID: "durable-native-turn", Name: platformDescribeTool, Arguments: json.RawMessage(`{"operationId":"personalInstructionsGet"}`)},
		{WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "model-invented-turn", Name: platformDescribeTool, Arguments: json.RawMessage(`{"operationId":"personalInstructionsGet"}`)},
	} {
		if _, err := f.tools[1].Execute(t.Context(), call); err == nil {
			t.Fatal("scope override accepted")
		}
	}
	if _, err := f.call(t, 1, `{"operationId":"personalInstructionsGet"}`); err != nil {
		t.Fatal(err)
	}
	output, err := f.call(t, 2, `{"operationId":"personalInstructionsGet"}`)
	if err != nil || !strings.Contains(string(output), "revision") || f.calls != 0 || f.operations.invokes != 1 {
		t.Fatalf("read=%s error=%v questions=%d", output, err, f.calls)
	}
	f.principals.principal.Status = "disabled"
	if _, err = f.call(t, 2, `{"operationId":"personalInstructionsGet"}`); err == nil || f.operations.invokes != 1 {
		t.Fatalf("revoked read error=%v", err)
	}
}

func TestNativePlatformToolsReuseDescribedWriteContractAcrossTurnsInSameConversation(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	resolver := newNativePlatformOperationTools(nil, f.principals, f.operations).(*nativePlatformOperationTools)
	resolveTurn := func(convID, turnID string) []agentruntime.RuntimeTool {
		tools, _, err := resolver.ResolveNativeTurnTools(t.Context(), f.principal, f.principal.WorkspaceIDs[0], convID, turnID, f.ask)
		if err != nil {
			t.Fatal(err)
		}
		return tools
	}
	callTool := func(tools []agentruntime.RuntimeTool, index int, turnID, args string) (json.RawMessage, error) {
		return tools[index].Execute(t.Context(), agentruntime.RuntimeToolCall{
			WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: turnID,
			Name: tools[index].Definition().ProviderName(), SourceCallID: "model-call", Arguments: json.RawMessage(args),
		})
	}
	// 第 1 轮显式 describe 写操作，记录该会话的合同摘要。
	turn1 := resolveTurn("conv-shared", "durable-native-turn")
	if _, err := callTool(turn1, 1, "durable-native-turn", `{"operationId":"personalInstructionsSave"}`); err != nil {
		t.Fatal(err)
	}
	// 同一会话第 2 轮不再重复 describe，直接调用写操作应自动恢复合同并进入真人确认流程。
	turn2 := resolveTurn("conv-shared", "durable-native-turn")
	if out, err := callTool(turn2, 2, "durable-native-turn", nativeWriteInput); err != nil || !json.Valid(out) || f.calls != 1 || f.operations.invokes != 1 {
		t.Fatalf("cross-turn write invoke failed: out=%s calls=%d invokes=%d err=%v", out, f.calls, f.operations.invokes, err)
	}
	// 另一个会话从未 describe 过，必须依然返回 ErrRuntimeToolContractRequired。
	otherConv := resolveTurn("conv-other", "durable-native-turn")
	if _, err := callTool(otherConv, 2, "durable-native-turn", nativeWriteInput); !errors.Is(err, agentruntime.ErrRuntimeToolContractRequired) {
		t.Fatalf("expected ErrRuntimeToolContractRequired in different conversation, got %v", err)
	}
}

func TestNativePlatformToolsContractCacheEvictsLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	resolver := newNativePlatformOperationTools(nil, nil, nil).(*nativePlatformOperationTools)
	resolver.maxCached = 2

	hot := conversationContractKey{userID: "u", workspaceID: "w", conversationID: "conv-hot"}
	mid := conversationContractKey{userID: "u", workspaceID: "w", conversationID: "conv-mid"}
	newest := conversationContractKey{userID: "u", workspaceID: "w", conversationID: "conv-new"}

	resolver.rememberContractDigest(hot, "op1", "d1")
	resolver.rememberContractDigest(mid, "op1", "d2")
	// 访问 hot 使其成为最近使用，随后写入 newest 应淘汰 mid 而保留 hot。
	if _, ok := resolver.rememberedContractDigest(hot, "op1"); !ok {
		t.Fatal("expected hot to be cached")
	}
	resolver.rememberContractDigest(newest, "op1", "d3")
	if _, ok := resolver.rememberedContractDigest(hot, "op1"); !ok {
		t.Fatal("expected hot to remain after LRU eviction")
	}
	if _, ok := resolver.rememberedContractDigest(mid, "op1"); ok {
		t.Fatal("expected least recently used mid to be evicted")
	}
}

type localNativeTestRepo struct {
	*chattest.MemoryRepository
}

func (localNativeTestRepo) CreateUserQuestion(context.Context, string, userquestionv1.CreateRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, nil
}
func (localNativeTestRepo) ListUserQuestions(context.Context, string, string, string) ([]userquestionv1.Question, error) {
	return nil, nil
}
func (localNativeTestRepo) GetUserQuestion(context.Context, string, string, string, string) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, nil
}
func (localNativeTestRepo) ReturnUserQuestion(context.Context, string, string, string, userquestionv1.ReturnRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, nil
}
func (localNativeTestRepo) InterruptUserQuestion(context.Context, string, string, string, userquestionv1.InterruptRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, nil
}
func (localNativeTestRepo) HeartbeatUserQuestion(context.Context, string, string, string, userquestionv1.HeartbeatRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, nil
}

type localNativeCapBridge struct {
	tools []agentruntime.RuntimeTool
}

func (b *localNativeCapBridge) Open(_ context.Context, _ iam.Principal, _, _, _ string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	b.tools = append(b.tools, tools...)
	return native.MCPServer{Name: "skymythos-platform"}, func() {}, nil
}

func newRunningLocalTurn(t *testing.T, repo *localNativeTestRepo, ws, userID string, sources []workspaceagent.InstructionSource) workspaceagent.Acceptance {
	t.Helper()
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: userID, Text: "read docs", IdempotencyKey: "local-native-docs",
		ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64),
		Instructions: &workspaceagent.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: sources},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "native-tools-test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	return accepted
}

func assertNoRuntimeTool(t *testing.T, tools []agentruntime.RuntimeTool, name string) {
	t.Helper()
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			t.Fatalf("unexpected tool %s", name)
		}
	}
}

func TestLocalCapabilitiesWithNativePlatformToolsAndSystemSkillReader(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	ws := f.principal.WorkspaceIDs[0]
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	consoleOps := &consoleAssetOperations{bridge: f.operations.platformOperationBridge, proposals: proposals}
	consoleTools, _, err := consoleOps.ResolveTurnTools(t.Context(), f.principal, ws, "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	assertNoRuntimeTool(t, consoleTools, "system_skill_read__v1")
	sources, err := chatInstructionResolver{
		personal: f.identity,
		skills: systemSkillsFixture{skills: []registry.ResolvedSystemSkill{{
			CapabilityID: "skill-billing",
			Name:         "billing-audit",
			Version:      "1.0.0",
			Files:        []skillbundle.File{{Path: "SKILL.md", Content: []byte("# Billing Audit Skill")}},
		}}},
	}.ResolveInstructions(t.Context(), f.principal, ws, workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	repo := &localNativeTestRepo{MemoryRepository: chattest.NewMemoryRepository()}
	accepted := newRunningLocalTurn(t, repo, ws, f.principal.SubjectID, sources)
	bridge := &localNativeCapBridge{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repo, Runtime: &platformAssistantRuntimeFixture{}, Principals: f.principals,
		PersonalMemory: workspacePersonalMemoryFixture{}, Models: stubWorkspaceModels{},
		SessionCapabilities: bridge, AssistantOperations: newNativePlatformOperationTools(consoleOps, f.principals, f.operations),
		WorkerID: "native-tools-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := native.RunRequest{WorkspaceID: ws, ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	acceptReq := api.Accept{
		Conversation: api.Conversation{ID: accepted.Conversation.ID, UserID: f.principal.SubjectID, WorkspaceID: ws, Type: string(workspaceagent.ConversationTypeAgentSession), AgentBotID: "assistant"},
		Turn:         api.Turn{ID: accepted.Turn.ID, UserID: f.principal.SubjectID, WorkspaceID: ws, ConversationID: accepted.Conversation.ID, Status: "running", Instructions: accepted.Turn.Instructions},
	}
	_, _, closeCap, err := worker.LocalCapabilities(t.Context(), f.principal, run, acceptReq)
	if err != nil {
		t.Fatalf("LocalCapabilities failed: %v", err)
	}
	defer closeCap()
	skillTool := requireSingleSkillReadTool(t, bridge.tools)
	out, err := skillTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: ws, TurnID: accepted.Turn.ID, Name: "system_skill_read__v1",
		Arguments: json.RawMessage(`{"skillId":"billing-audit","path":"SKILL.md"}`),
	})
	if err != nil || !strings.Contains(string(out), "Billing Audit Skill") {
		t.Fatalf("read system skill failed: out=%s err=%v", out, err)
	}
	if _, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{AdditionalTools: append(append([]agentruntime.RuntimeTool(nil), consoleTools...), skillTool)}); err != nil {
		t.Fatalf("ResolveTurnRuntimeTools conflict with consoleAssetOperations: %v", err)
	}
}

func requireSingleSkillReadTool(t *testing.T, tools []agentruntime.RuntimeTool) agentruntime.RuntimeTool {
	t.Helper()
	var matched []agentruntime.RuntimeTool
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "system_skill_read__v1" {
			matched = append(matched, tool)
		}
	}
	if len(matched) != 1 {
		t.Fatalf("expected exactly 1 system_skill_read__v1 tool, got %d", len(matched))
	}
	return matched[0]
}
