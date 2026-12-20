package application

import (
	"container/list"
	"context"
	"crypto/rand"
	"encoding/json"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type conversationContractKey struct {
	userID, workspaceID, conversationID string
}

const defaultMaxCachedContractConversations = 1024

type conversationContractCacheEntry struct {
	key conversationContractKey
	ops map[string]string
}

// nativePlatformOperationTools 只提供工具，不持有或调用平台模型循环。
// 内嵌的 resolver 保留旧 Console 工具；原生个人助手由 Worker 的明确条件选择本入口。
type nativePlatformOperationTools struct {
	workspaceagent.TurnToolResolver
	principals   platformAssistantPrincipals
	operations   platformAssistantOperations
	capabilities skybotCapabilityManager
	contractsMu  sync.Mutex
	maxCached    int
	// 按用户、工作区与会话用 LRU 记住已显式 describe 过的操作合同摘要，避免写操作跨轮复用时误报 tool_contract_required。
	describedDigests map[conversationContractKey]*list.Element
	describedOrder   *list.List
}

func newNativePlatformOperationTools(fallback workspaceagent.TurnToolResolver, principals platformAssistantPrincipals, operations platformAssistantOperations, capabilities ...skybotCapabilityManager) workspaceagent.TurnToolResolver {
	var mgr skybotCapabilityManager
	if len(capabilities) > 0 {
		mgr = capabilities[0]
	}
	return &nativePlatformOperationTools{
		TurnToolResolver: fallback,
		principals:       principals,
		operations:       operations,
		capabilities:     mgr,
		maxCached:        defaultMaxCachedContractConversations,
		describedDigests: map[conversationContractKey]*list.Element{},
		describedOrder:   list.New(),
	}
}

func (r *nativePlatformOperationTools) contractCacheLimit() int {
	if r.maxCached > 0 {
		return r.maxCached
	}
	return defaultMaxCachedContractConversations
}

func (r *nativePlatformOperationTools) rememberContractDigest(key conversationContractKey, operationID, digest string) {
	if key.conversationID == "" || operationID == "" || digest == "" {
		return
	}
	r.contractsMu.Lock()
	defer r.contractsMu.Unlock()
	if r.describedDigests == nil {
		r.describedDigests = map[conversationContractKey]*list.Element{}
	}
	if r.describedOrder == nil {
		r.describedOrder = list.New()
	}
	if elem, ok := r.describedDigests[key]; ok {
		entry := elem.Value.(*conversationContractCacheEntry)
		entry.ops[operationID] = digest
		r.describedOrder.MoveToFront(elem)
		return
	}
	if len(r.describedDigests) >= r.contractCacheLimit() {
		if oldest := r.describedOrder.Back(); oldest != nil {
			entry := oldest.Value.(*conversationContractCacheEntry)
			delete(r.describedDigests, entry.key)
			r.describedOrder.Remove(oldest)
		}
	}
	entry := &conversationContractCacheEntry{
		key: key,
		ops: map[string]string{operationID: digest},
	}
	r.describedDigests[key] = r.describedOrder.PushFront(entry)
}

func (r *nativePlatformOperationTools) rememberedContractDigest(key conversationContractKey, operationID string) (string, bool) {
	if key.conversationID == "" || operationID == "" {
		return "", false
	}
	r.contractsMu.Lock()
	defer r.contractsMu.Unlock()
	elem, ok := r.describedDigests[key]
	if !ok {
		return "", false
	}
	r.describedOrder.MoveToFront(elem)
	entry := elem.Value.(*conversationContractCacheEntry)
	digest, exists := entry.ops[operationID]
	return digest, exists
}

// ResolveNativeTurnTools 将本人、Workspace 和持久 Turn ID 绑定到平台与个人记忆工具。
// askUser 是同轮真实持久提问端口；变更确认不授予业务权限，最终仍走当前 IAM 与原 handler。
func (r *nativePlatformOperationTools) ResolveNativeTurnTools(ctx context.Context, principal iam.Principal, workspaceID, conversationID, turnID string, askUser agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, string, error) {
	if r.principals == nil || r.operations == nil || principal.IsService() || turnID == "" || askUser.Definition().ProviderName() != agentruntime.NativeAskUserTool {
		return nil, "", workspaceagent.ErrForbidden
	}
	assistant := &larkPlatformAssistant{principals: r.principals, operations: r.operations}
	current, err := assistant.authorize(ctx, principal.SubjectID, workspaceID)
	if err != nil || platformPrincipalFingerprint(current) != platformPrincipalFingerprint(principal) {
		return nil, "", workspaceagent.ErrForbidden
	}
	session := &nativePlatformOperationSession{
		resolver:    r,
		contractKey: conversationContractKey{userID: principal.SubjectID, workspaceID: workspaceID, conversationID: conversationID},
		platform:    &platformAssistantToolSession{assistant: assistant, userID: principal.SubjectID, workspaceID: workspaceID, requestID: turnID, described: map[string]bool{}, contracts: map[string]json.RawMessage{}},
		askUser:     askUser, capabilities: r.capabilities, fingerprint: platformPrincipalFingerprint(principal), epoch: rand.Text(), prepared: map[string]*nativePreparedOperation{},
	}
	definitions := platformOperationToolDefinitions()
	definitions[2].Timeout = time.Hour
	definitions[2].Interaction = agentruntime.RuntimeInteractionUserQuestion
	definitions[2].Description += " Mutations synchronously show a persisted confirmation and wait for the human; do not run parallel operations while confirmation is pending."
	search, save := definitions[0], definitions[2]
	search.Name = "personal_memory_search"
	search.Description = "Search the current human's persistent personal memories, or read an exact id. Returns current id, content and revision. Use before correcting a preference; conversation files are not personal memory."
	search.InputSchema = json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","maxLength":2000},"id":{"type":"string","maxLength":128}},"additionalProperties":false}`)
	save.Name = "personal_memory_save"
	save.Description = "Persist a personal preference or correct an existing personal memory. Create with expectedRevision=0 and no id; update with the same id and the revision returned by personal_memory_search. The tool displays a persisted human confirmation before writing. A cancelled result ends this change. Never substitute a conversation file for persistent memory."
	save.InputSchema = json.RawMessage(`{"type":"object","required":["category","title","content","expectedRevision"],"properties":{"id":{"type":"string"},"category":{"type":"string","enum":["preference","expertise","identity_goal",""]},"title":{"type":"string"},"content":{"type":"string"},"expectedRevision":{"type":"integer","minimum":0},"expirationDate":{"type":"string","format":"date"}},"additionalProperties":false}`)
	definitions = append(definitions, search, save)
	prompt := platformAssistantSystemPrompt + "\n原生工具的逻辑名不是可调用的完整名称。以当前工具声明为准，保留服务前缀与 __v1 后缀；Pi 中个人记忆查询为 mcp_skymythos-platform_personal_memory_search__v1，保存为 mcp_skymythos-platform-interaction_personal_memory_save__v1。平台操作搜索为 mcp_skymythos-platform_platform_operations_search__v1，合同为 mcp_skymythos-platform_platform_operation_describe__v1，执行为 mcp_skymythos-platform-interaction_platform_operation_invoke__v1。不要省略后缀或替换服务前缀；个人记忆必须经这些工具保存，写会话文件不能代替。平台执行工具返回 status=cancelled 表示真人在确认卡中撤销或拒绝了该次请求，属于用户决定，不是权限或服务故障。立即停止该次变更，仅说明已取消并保留原状；不要重试、再次索要确认或提出替代修改方案。"
	if r.capabilities != nil {
		definitions = append(definitions, skybotCapabilityToolDefinitions()...)
		prompt += skybotCapabilityPromptGuidance
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, session)
	return tools, prompt, err
}

type nativePreparedOperation struct {
	operation *botchannel.AssistantPreparedOperation
	attempted bool
	result    json.RawMessage
	err       error
}

type nativePlatformOperationSession struct {
	resolver           *nativePlatformOperationTools
	contractKey        conversationContractKey
	platform           *platformAssistantToolSession
	askUser            agentruntime.RuntimeTool
	capabilities       skybotCapabilityManager
	fingerprint, epoch string
	mu                 sync.Mutex
	prepared           map[string]*nativePreparedOperation
}

func (s *nativePlatformOperationSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if call.WorkspaceID != s.platform.workspaceID || call.TurnID != s.platform.requestID {
		return nil, workspaceagent.ErrForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorize(ctx); err != nil {
		return nil, err
	}
	switch call.Name {
	case skybotCapabilitySearchTool, skybotCapabilityInstallTool, skybotCapabilityUninstallTool:
		return s.executeSkybotCapabilityTool(ctx, call)
	case "personal_memory_search__v1":
		return s.searchPersonalMemory(ctx, call)
	case "personal_memory_save__v1":
		return s.invokePersonalMemory(ctx, call, "personalMemorySave", nil, call.Arguments)
	}
	var input platformOperationInput
	if json.Unmarshal(call.Arguments, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	if call.Name != platformInvokeTool {
		out, err := s.platform.ExecuteRuntimeTool(ctx, call)
		if err == nil && call.Name == platformDescribeTool && s.resolver != nil {
			s.platform.mu.Lock()
			describedContract := s.platform.contracts[input.OperationID]
			s.platform.mu.Unlock()
			if len(describedContract) > 0 {
				s.resolver.rememberContractDigest(s.contractKey, input.OperationID, authorityDataDigest(describedContract))
			}
		}
		return out, err
	}
	return s.invoke(ctx, call, input)
}

func (s *nativePlatformOperationSession) searchPersonalMemory(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var input struct{ Query, ID string }
	if json.Unmarshal(call.Arguments, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	if input.ID != "" {
		return s.invokePersonalMemory(ctx, call, "personalMemoryGet", map[string]any{"memoryId": input.ID}, nil)
	}
	return s.invokePersonalMemory(ctx, call, "personalMemoryList", map[string]any{"query": input.Query, "size": 20}, nil)
}

// invokePersonalMemory 复用当前合同与原生确认路径，不另开记忆写入口。
func (s *nativePlatformOperationSession) invokePersonalMemory(ctx context.Context, call agentruntime.RuntimeToolCall, operation string, query map[string]any, body json.RawMessage) (json.RawMessage, error) {
	if _, err := s.platform.execute(ctx, platformDescribeTool, platformOperationInput{OperationID: operation}); err != nil {
		return nil, err
	}
	rawQuery, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	input := platformOperationInput{OperationID: operation, Query: rawQuery, Body: body}
	call.Arguments, err = json.Marshal(input)
	if err != nil {
		return nil, err
	}
	call.Name = platformInvokeTool
	return s.invoke(ctx, call, input)
}

func (s *nativePlatformOperationSession) invoke(ctx context.Context, call agentruntime.RuntimeToolCall, input platformOperationInput) (json.RawMessage, error) {
	if err := s.validateContract(ctx, input.OperationID); err != nil {
		return nil, err
	}
	known, err := s.platform.operationReadOnly(input.OperationID)
	if err != nil {
		return nil, workspaceagent.ErrInvalid
	}
	if known {
		return s.platform.ExecuteRuntimeTool(ctx, call)
	}
	result, err := s.mutate(ctx, call, input)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]json.RawMessage{"result": result})
}

func (s *nativePlatformOperationSession) tryAutoDescribeContract(ctx context.Context, id string, current json.RawMessage) error {
	// 同一会话内之前轮次已显式 describe 过且当前合同未变更时，恢复本轮合同缓存以支持写操作跨轮复用；
	// 纯只读查询自动补读当前合同；首次未读过的写操作仍严格要求先显式调用 platform_operation_describe。
	if s.resolver != nil {
		if prevDigest, ok := s.resolver.rememberedContractDigest(s.contractKey, id); ok {
			if authorityDataDigest(current) != prevDigest {
				return workspaceagent.ErrConflict
			}
			_, err := s.platform.execute(ctx, platformDescribeTool, platformOperationInput{OperationID: id})
			return err
		}
	}
	var contract struct {
		Operation struct {
			ReadOnly *bool `json:"readOnly"`
		} `json:"operation"`
	}
	if json.Unmarshal(current, &contract) == nil && contract.Operation.ReadOnly != nil && *contract.Operation.ReadOnly {
		_, err := s.platform.execute(ctx, platformDescribeTool, platformOperationInput{OperationID: id})
		return err
	}
	return agentruntime.ErrRuntimeToolContractRequired
}

func (s *nativePlatformOperationSession) validateContract(ctx context.Context, id string) error {
	s.platform.mu.Lock()
	cached := s.platform.contracts[id]
	s.platform.mu.Unlock()
	current, err := s.platform.assistant.operations.Describe(ctx, s.platform.userID, id)
	if err != nil {
		return err
	}
	if len(cached) == 0 {
		return s.tryAutoDescribeContract(ctx, id, current)
	}
	if authorityDataDigest(current) != authorityDataDigest(cached) {
		return workspaceagent.ErrConflict
	}
	return nil
}

func (s *nativePlatformOperationSession) authorize(ctx context.Context) error {
	_, err := s.authorizedPrincipal(ctx)
	return err
}

func (s *nativePlatformOperationSession) authorizedPrincipal(ctx context.Context) (iam.Principal, error) {
	if err := ctx.Err(); err != nil {
		return iam.Principal{}, err
	}
	principal, err := s.platform.assistant.authorize(ctx, s.platform.userID, s.platform.workspaceID)
	if err != nil || platformPrincipalFingerprint(principal) != s.fingerprint {
		return iam.Principal{}, workspaceagent.ErrForbidden
	}
	return principal, nil
}

func (s *nativePlatformOperationSession) prepare(ctx context.Context, input platformOperationInput) (*nativePreparedOperation, map[string]any, error) {
	var query map[string]any
	if len(input.Query) > 0 && json.Unmarshal(input.Query, &query) != nil {
		return nil, nil, workspaceagent.ErrInvalid
	}
	preparer, ok := s.platform.assistant.operations.(assistantOperationPreparer)
	if !ok {
		return nil, nil, workspaceagent.ErrCapabilityUnavailable
	}
	current, err := preparer.PrepareAssistantOperation(ctx, s.platform.userID, input.OperationID, query, input.Body)
	if err != nil {
		return nil, nil, err
	}
	if current == nil || current.OperationID != input.OperationID || current.ContractDigest != authorityDataDigest(s.platform.contracts[input.OperationID]) {
		return nil, nil, workspaceagent.ErrConflict
	}
	prepared, err := s.freezePrepared(input.OperationID, current)
	return prepared, query, err
}

func (s *nativePlatformOperationSession) freezePrepared(id string, current *botchannel.AssistantPreparedOperation) (*nativePreparedOperation, error) {
	previous := s.prepared[id]
	if previous != nil {
		if previous.operation.ID != current.ID || previous.operation.ContractDigest != current.ContractDigest {
			return nil, workspaceagent.ErrConflict
		}
		return previous, nil
	}
	prepared := &nativePreparedOperation{operation: current}
	s.prepared[id] = prepared
	return prepared, nil
}

func (s *nativePlatformOperationSession) mutate(ctx context.Context, call agentruntime.RuntimeToolCall, input platformOperationInput) (json.RawMessage, error) {
	prepared, query, err := s.prepare(ctx, input)
	if err != nil {
		return nil, err
	}
	if prepared.attempted {
		return append(json.RawMessage(nil), prepared.result...), prepared.err
	}
	if !time.Now().Before(prepared.operation.ExpiresAt) {
		return nil, workspaceagent.ErrConflict
	}
	approved, err := s.confirm(ctx, call, prepared.operation)
	if err != nil {
		return nil, err
	}
	if !approved {
		prepared.attempted = true
		prepared.result = json.RawMessage(`{"status":"cancelled","reason":"用户已取消或拒绝此次变更，未执行。保留原记录并结束此次操作，不再请求确认；仅在用户的新消息明确重新发起时继续。"}`)
		return prepared.result, nil
	}
	if err = s.authorize(ctx); err != nil {
		return nil, err
	}
	// 等待期间目录与参数可能变化；复验不延长首次冻结的有效期。
	if _, _, err = s.prepare(ctx, input); err != nil {
		return nil, err
	}
	if !time.Now().Before(prepared.operation.ExpiresAt) {
		return nil, workspaceagent.ErrConflict
	}
	prepared.attempted = true
	prepared.result, prepared.err = s.platform.assistant.operations.Invoke(ctx, s.platform.userID, s.platform.requestID, input.OperationID, query, prepared.operation.Body)
	return prepared.result, prepared.err
}

func (s *nativePlatformOperationSession) confirm(ctx context.Context, call agentruntime.RuntimeToolCall, operation *botchannel.AssistantPreparedOperation) (bool, error) {
	ctx, cancel := context.WithDeadline(ctx, operation.ExpiresAt)
	defer cancel()
	// epoch 防止重建工具实例时把旧等待/旧批准自动接管为新批准；业务幂等键仍固定为 Turn ID。
	return workspaceagent.ConfirmRuntimeOperation(ctx, s.askUser, call, "platform-operation:"+s.epoch+":"+operation.ID, operation.Summary)
}
