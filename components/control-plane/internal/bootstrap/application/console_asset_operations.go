package application

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/operation"
)

// consoleAssetOperations 复用平台目录和原 handler；只读查询直接执行，发布写入持久提案。
// 工具不能批准自己的提案。批准端使用提案 ID 派生的稳定键，不采用模型 call ID。
type consoleAssetOperations struct {
	bridge    *platformOperationBridge
	proposals *workspaceagent.ProposalService
	logger    *slog.Logger
	assets    *assetlibrary.Service
}

type consoleAssetToolSession struct {
	operations                                  *consoleAssetOperations
	userID, workspaceID, conversationID, turnID string
	contracts                                   map[string]json.RawMessage
	failures                                    map[string]int
	stopped                                     bool
	callMu                                      sync.Mutex
	mu                                          sync.Mutex
}

func (operations *consoleAssetOperations) ResolveTurnTools(_ context.Context, principal iam.Principal, workspaceID, conversationID, turnID string) ([]agentruntime.RuntimeTool, string, error) {
	if operations == nil || operations.bridge == nil || operations.proposals == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, "", workspaceagent.ErrForbidden
	}
	session := &consoleAssetToolSession{operations: operations, userID: principal.SubjectID, workspaceID: workspaceID, conversationID: conversationID, turnID: turnID, contracts: map[string]json.RawMessage{}}
	definitions := platformOperationToolDefinitions()
	definitions[2].Description = "Invoke a previously described read-only platform operation, or prepare an asset publishing/promotion confirmation using a described contract or the publish contract returned by platform_assets_search. Mutations NEVER execute here; the human must confirm the persisted proposal. Supported writes: marketplaceAssetPublish, marketplaceAssetPromote, flowPublish, worknodePublish, capabilitySkillDraftPublish, capabilityPublish, environmentConfigPublish, coworkDefinitionPublish. All other writes are rejected."
	if operations.assets != nil {
		definitions = append(definitions, consoleAssetSearchDefinition())
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, session)
	return tools, consoleAssetOperationsPrompt, err
}

func (session *consoleAssetToolSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if call.TurnID != session.turnID || call.WorkspaceID != session.workspaceID {
		return nil, workspaceagent.ErrForbidden
	}
	// 将并行工具调用与本轮终止状态串行化，避免失败后继续派发。
	session.callMu.Lock()
	defer session.callMu.Unlock()
	principal, err := session.authorize(ctx)
	if err != nil {
		return nil, err
	}
	session.mu.Lock()
	stopped := session.stopped
	session.mu.Unlock()
	if stopped {
		return nil, agentruntime.ErrPlatformOperationRejected
	}
	if call.Name == platformAssetsSearchTool {
		return session.searchAssets(ctx, principal, call.Arguments)
	}
	var input platformOperationInput
	if json.Unmarshal(call.Arguments, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	return session.execute(ctx, call.Name, input)
}

func (session *consoleAssetToolSession) execute(ctx context.Context, name string, input platformOperationInput) (json.RawMessage, error) {
	switch name {
	case platformSearchTool:
		var query string
		if len(input.Query) > 0 && json.Unmarshal(input.Query, &query) != nil {
			return nil, workspaceagent.ErrInvalid
		}
		return session.operations.bridge.Search(ctx, session.userID, query, input.Limit)
	case platformDescribeTool:
		contract, err := session.operations.bridge.Describe(ctx, session.userID, input.OperationID)
		if err == nil {
			session.mu.Lock()
			session.contracts[input.OperationID] = contract
			session.mu.Unlock()
		}
		return contract, err
	case platformInvokeTool:
		return session.invoke(ctx, input)
	default:
		return nil, workspaceagent.ErrInvalid
	}
}

func (session *consoleAssetToolSession) authorize(ctx context.Context) (iam.Principal, error) {
	if err := ctx.Err(); err != nil {
		return iam.Principal{}, err
	}
	bridge := session.operations.bridge
	bridge.mu.RLock()
	principals := bridge.principals
	bridge.mu.RUnlock()
	if principals == nil {
		return iam.Principal{}, workspaceagent.ErrForbidden
	}
	principal, err := principals.ResolveActivePrincipal(ctx, session.userID)
	if err != nil || principal.SubjectID != session.userID || principal.Status != iam.UserActive || principal.IsService() || !principal.CanAccessWorkspace(session.workspaceID) {
		return iam.Principal{}, workspaceagent.ErrForbidden
	}
	return principal, nil
}

func (session *consoleAssetToolSession) invoke(ctx context.Context, input platformOperationInput) (json.RawMessage, error) {
	var contract struct {
		Operation struct {
			ReadOnly   *bool                 `json:"readOnly"`
			Parameters []operation.Parameter `json:"parameters"`
		} `json:"operation"`
	}
	session.mu.Lock()
	raw := session.contracts[input.OperationID]
	session.mu.Unlock()
	if len(raw) == 0 {
		return platformBridgeFailure("rejected", "请先 describe 读取操作合同。"), nil
	}
	if json.Unmarshal(raw, &contract) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	if contract.Operation.ReadOnly == nil {
		return platformBridgeFailure("rejected", "操作合同缺少只读声明；未执行。"), nil
	}
	var query map[string]any
	if len(input.Query) > 0 && json.Unmarshal(input.Query, &query) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	if *contract.Operation.ReadOnly {
		return session.read(ctx, input, query, contract.Operation.Parameters)
	}
	if !workspaceagent.AssetPublishOperationAllowed(input.OperationID) {
		return platformBridgeFailure("rejected", "此工具只开放资产发布/晋升写操作；未执行。"), nil
	}
	return session.propose(ctx, input, query)
}

func (session *consoleAssetToolSession) propose(ctx context.Context, input platformOperationInput, query map[string]any) (json.RawMessage, error) {
	prepared, err := session.operations.bridge.PrepareAssistantOperation(ctx, session.userID, input.OperationID, query, input.Body)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(workspaceagent.AssetPublishOperation{OperationID: input.OperationID, Query: query, Body: prepared.Body, ContractDigest: prepared.ContractDigest, ExpiresAt: prepared.ExpiresAt})
	if err != nil {
		return nil, err
	}
	proposal, err := session.operations.proposals.Propose(ctx, workspaceagent.ProposeActionRequest{ConversationID: session.conversationID, TurnID: session.turnID, WorkspaceID: session.workspaceID, UserID: session.userID, Kind: workspaceagent.ActionAssetPublish, Summary: truncateRunes(prepared.Summary, 1000), Payload: payload})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"type": "action_form", "actionType": proposal.Kind, "proposalId": proposal.ID, "status": proposal.Status, "summary": proposal.Summary, "result": proposal.Result, "executed": proposal.Result != nil})
}

// Execute 只消费服务端批准的冻结参数；合同变更或确认过期均不调用业务 handler。
// API 拒绝、受理或未知结果也保存真实回执，不能被 proposal.applied 误解为发布成功。
func (operations *consoleAssetOperations) Execute(ctx context.Context, request workspaceagent.ActionExecutionRequest) (workspaceagent.ActionResult, error) {
	if request.Kind != workspaceagent.ActionAssetPublish || request.UserID != request.Principal.SubjectID {
		return workspaceagent.ActionResult{}, workspaceagent.ErrForbidden
	}
	if !request.Principal.CanAccessWorkspace(request.WorkspaceID) || request.IdempotencyKey == "" || request.ProposalID == "" {
		return workspaceagent.ActionResult{}, workspaceagent.ErrForbidden
	}
	input, err := operations.validatePublication(ctx, request)
	if err != nil {
		return workspaceagent.ActionResult{}, err
	}
	receipt, err := operations.bridge.Invoke(ctx, request.UserID, request.IdempotencyKey, input.OperationID, input.Query, input.Body)
	if err != nil {
		return workspaceagent.ActionResult{}, err
	}
	return workspaceagent.ActionResult{ResourceKind: "asset_publish_receipt", ResourceID: request.ProposalID, Receipt: receipt}, nil
}

func (operations *consoleAssetOperations) validatePublication(ctx context.Context, request workspaceagent.ActionExecutionRequest) (workspaceagent.AssetPublishOperation, error) {
	var input workspaceagent.AssetPublishOperation
	if json.Unmarshal(request.Payload, &input) != nil || !workspaceagent.AssetPublishOperationAllowed(input.OperationID) {
		return input, workspaceagent.ErrInvalid
	}
	if !time.Now().Before(input.ExpiresAt) {
		return input, workspaceagent.ErrConflict
	}
	prepared, err := operations.bridge.PrepareAssistantOperation(ctx, request.UserID, input.OperationID, input.Query, input.Body)
	if err != nil {
		return input, err
	}
	if prepared.ContractDigest != input.ContractDigest {
		return input, workspaceagent.ErrConflict
	}
	return input, nil
}

const consoleAssetOperationsPrompt = `你可以通过 platform_operations_search → platform_operation_describe → platform_operation_invoke 查询并准备员工定义、Skill、Task Flow、Task Node、MCP 和 Environment 配置模板的发布/晋升。目录不是权限证明，调用以当前用户实时权限和业务校验为准。已有草稿的发布不要退回创建表单，不要声称只能到页面点击。
上述写操作限制仅约束接口调用，不限制直接编写候选内容。当前消息带 authoring 时，按编写协议生成或修改候选正文，由页面回填并由用户确认创建或保存；不需要创建接口或表单工具，不用发布/晋升提案替代编写。
本工具的写操作只生成待确认提案，必须明确告诉用户尚未执行；工具没有批准能力。发布新版本默认沿用当前范围，改为公开须由用户指定；公开意图、版本、notes、目标范围、Workspace 和 revision 必须明确，缺少时先查询或询问。确认卡展示冻结参数，原草稿变化会由 CAS 拒绝。
员工实例不可发布，发布其绑定的员工定义。Task Node 的 API 名是 worknode；执行库 Flow 与市场模板、Automations 不是同一对象。Environment 本体没有市场上架生命周期，environmentConfigPublish 只发布资产配置模板。Skill 包上传、凭据写入等未开放操作应准确说明，不得索要秘密或通过其它工具绕过。
按名称查找市场资产并发布时，优先调用 platform_assets_search；它在一次查询中返回 当前 workspace 和 public 可见范围里的真实资源 ID、scope、维护权限、草稿版本和 revision，并提供 marketplaceAssetPublish 的完整合同，无需再 search/describe/list/get。员工市场中的员工定义使用 kind=agent，不要用员工实例或形成记录替代市场资产。
依据搜索返回的唯一候选和发布合同直接用 platform_operation_invoke 准备 marketplaceAssetPublish 确认。total>1 或 hasMore=true 时先消歧/缩小搜索，不选择第一个；无匹配或依赖失败时说明真实结果。canMaintain 不是发布成功，保留原 scope；缺草稿、版本、notes 等必填信息时先询问，不猜 ID、版本或发布说明，不自动晋升或批准。未提供资源搜索工具的旧环境仍可通过接口目录逐项查询。
资源作用域不是身份字段。严格按 describe 的 query/body 合同传参；只读 query 声明 workspaceId 且未提供时，工具默认当前 Conversation Workspace，显式提供的作用域仍由原 API 鉴权；未声明的字段不得添加。发布 body 的 scope、version、revision 不自动补写或改写。
查询返回 rejected/invalid_request 时先读原合同与错误码，只允许一次有依据的参数纠正；再次失败必须停止，不得靠更换 query、call ID、search 或 describe 继续盲试。工具会强制终止同一 operation 的重复失败。
成功必须依据实际回执；pending/confirmation_required 不是发布成功，accepted 不是完成，unknown 必须查询真实状态，不新建发布提案重试。`

const platformAssetsSearchTool = "platform_assets_search__v1"

func consoleAssetSearchDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Name: "platform_assets_search", Version: "v1", Kind: agentruntime.RuntimeToolQuery,
		Scope: agentruntime.RuntimeToolScopeIdentity, Timeout: 60 * time.Second, MaxOutputBytes: 256 << 10,
		Description:  "Find actual Capabilities assets by name: employees/agent definitions, Skills, MCP, Flow, Task Node and CLI assets. Searches the current Workspace and public in one call. Returns IDs, real scope, draft version when known, revision and maintenance authority, without content or credentials. Includes and describes the marketplaceAssetPublish contract, so the next platform_operation_invoke can prepare confirmation without another describe. More than one match or hasMore=true requires disambiguation. Search never publishes or approves anything.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":200},"kind":{"type":"string","enum":["agent","skill","mcp","flow","worknode","cli"]},"limit":{"type":"integer","minimum":1,"maximum":50}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// searchAssets 一次返回授权资源与原发布合同，隐藏固定的范围查询和合同发现步骤。
// 例如“代码审查官”→ public 草稿元数据及发布合同；依赖失败返回错误，不伪装成未找到。
// 合同缓存只减少模型往返，发布仍走原提案与批准时的实时权限、CAS 校验。
func (session *consoleAssetToolSession) searchAssets(ctx context.Context, principal iam.Principal, raw json.RawMessage) (json.RawMessage, error) {
	if session.operations.assets == nil {
		return nil, workspaceagent.ErrForbidden
	}
	var input struct {
		Query string            `json:"query"`
		Kind  assetlibrary.Kind `json:"kind"`
		Limit int               `json:"limit"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	result, err := session.operations.assets.Search(ctx, principal, assetlibrary.SearchRequest{Query: input.Query, Kind: input.Kind, Limit: input.Limit, WorkspaceID: session.workspaceID})
	if err != nil {
		return nil, err
	}
	contract, err := session.operations.bridge.Describe(ctx, session.userID, "marketplaceAssetPublish")
	if err != nil {
		return nil, err
	}
	var described struct {
		Operation struct {
			ID       string `json:"operationId"`
			ReadOnly *bool  `json:"readOnly"`
		} `json:"operation"`
	}
	if json.Unmarshal(contract, &described) != nil || described.Operation.ID != "marketplaceAssetPublish" || described.Operation.ReadOnly == nil || *described.Operation.ReadOnly {
		return nil, workspaceagent.ErrInvalid
	}
	session.mu.Lock()
	session.contracts[described.Operation.ID] = contract
	session.mu.Unlock()
	return json.Marshal(struct {
		assetlibrary.SearchResult
		PublishContract json.RawMessage `json:"publishContract"`
	}{SearchResult: result, PublishContract: contract})
}
