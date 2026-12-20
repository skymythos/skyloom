package workspaceagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	PrepareWorkflowToolName = "prepare_workflow__v1"
	StartWorkflowToolName   = "start_workflow__v1"
	GetWorkflowToolName     = "get_workflow__v1"
)

type WorkflowTaskReader interface {
	Snapshot(context.Context, string, string) (taskcontract.Snapshot, error)
}

type WorkflowProposalToolsConfig struct {
	Proposals   *ProposalService
	ActionModes *ActionModeService
	Tasks       WorkflowTaskReader
	// 取消和删除复用 Task 服务；未接入实时身份解析时不暴露管理工具。
	TaskControl WorkflowTaskController
	TaskDeleter WorkflowTaskDeleter
	Principals  PrincipalResolver
	// DefaultModel 只在用户选择云端且当前会话没有云端模型时解析个人凭据。
	// 显式模型失效不得通过这个入口切换为默认模型。
	DefaultModel func(context.Context) (ModelLock, error)
}

// WorkflowProposalTools 解析与单个 Turn 权限绑定的 Workflow 工具。
// 每次执行变更前都会重新读取 ActionMode，确保策略降级立即阻止自动执行。
type WorkflowProposalTools struct{ config WorkflowProposalToolsConfig }

func NewWorkflowProposalTools(config WorkflowProposalToolsConfig) (*WorkflowProposalTools, error) {
	if config.Proposals == nil || config.ActionModes == nil || config.Tasks == nil {
		return nil, ErrInvalid
	}
	return &WorkflowProposalTools{config: config}, nil
}

type PrepareWorkflowInput struct {
	WorkspaceID     string                       `json:"workspaceId"`
	Title           string                       `json:"title"`
	Goal            string                       `json:"goal"`
	Repository      string                       `json:"repository"`
	BaseBranch      string                       `json:"baseBranch"`
	Plan            string                       `json:"plan"`
	ExecutionTarget taskcontract.ExecutionTarget `json:"executionTarget,omitempty"`
	ModelRef        taskcontract.ModelRef        `json:"modelRef,omitempty"`
}

type workflowProposalOutput struct {
	ProposalID       string                       `json:"proposalId"`
	Status           ProposalStatus               `json:"status"`
	TaskID           string                       `json:"taskId,omitempty"`
	Link             string                       `json:"link,omitempty"`
	RequiresApproval bool                         `json:"requiresApproval"`
	PlanPreview      bool                         `json:"planPreview"`
	ExecutionTarget  taskcontract.ExecutionTarget `json:"executionTarget"`
}

type workflowStatusOutput struct {
	ProposalID      string                       `json:"proposalId"`
	ProposalStatus  ProposalStatus               `json:"proposalStatus"`
	TaskID          string                       `json:"taskId,omitempty"`
	TaskStatus      taskcontract.TaskStatus      `json:"taskStatus,omitempty"`
	WorkNodes       []workflowWorkNodeStatus     `json:"workNodes,omitempty"`
	ExecutionTarget taskcontract.ExecutionTarget `json:"executionTarget"`
}

type workflowWorkNodeStatus struct {
	ID      string                   `json:"id"`
	Title   string                   `json:"title"`
	Status  taskcontract.StageStatus `json:"status"`
	Attempt int                      `json:"attempt"`
	Failure string                   `json:"failure,omitempty"`
}

func (resolver *WorkflowProposalTools) ResolveTurnTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	if resolver == nil || resolver.config.Proposals == nil || principal.SubjectID == "" || principal.SubjectID != turn.UserID || !principal.CanAccessWorkspace(turn.WorkspaceID) || turn.ID == "" || turn.ConversationID == "" || !ValidWorkMode(turn.WorkMode) || !validModelLock(turn.Model) {
		return nil, "", ErrForbidden
	}
	definitions := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolProposal, Name: "prepare_workflow", Version: "v1", Description: "为用户实际目标准备 Workflow 任务提案和可读计划；Git 连接按仓库地址自动解析，无需 Connector ID；default + automatic 时会直接创建并启动真实 Task，禁止用于可用性探测或创建占位任务。仅在云 Sandbox 执行，plan 模式下绝不启动执行。", InputSchema: json.RawMessage(prepareWorkflowInputSchema), OutputSchema: json.RawMessage(prepareWorkflowOutputSchema), Timeout: 30 * time.Second, MaxOutputBytes: 64 << 10},
		{Kind: agentruntime.RuntimeToolCommand, Name: "start_workflow", Version: "v1", Description: "为用户已授权的实际目标，在当前批准策略允许时启动同一会话已有的 Workflow 提案；禁止用于可用性探测。已 applied 的提案只返回原 Task，不会重跑或新建。", InputSchema: json.RawMessage(workflowProposalReferenceSchema), OutputSchema: json.RawMessage(workflowProposalOutputSchema), Timeout: 30 * time.Second, MaxOutputBytes: 64 << 10},
		{Kind: agentruntime.RuntimeToolQuery, Name: "get_workflow", Version: "v1", Description: "查询同一会话 Workflow 提案对应的真实 Task 与 WorkNode 状态。", InputSchema: json.RawMessage(workflowProposalReferenceSchema), OutputSchema: json.RawMessage(workflowStatusOutputSchema), Timeout: 30 * time.Second, MaxOutputBytes: 256 << 10},
	}
	definitions = append(definitions, resolver.managementDefinitions()...)
	executor := agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.TurnID != turn.ID || call.WorkspaceID != turn.WorkspaceID {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		switch call.Name {
		case PrepareWorkflowToolName:
			return resolver.prepare(callCtx, principal, turn, call.Arguments)
		case StartWorkflowToolName:
			return resolver.start(callCtx, principal, turn, call.Arguments)
		case GetWorkflowToolName:
			return resolver.get(callCtx, principal, turn, call.Arguments)
		case CancelWorkflowToolName, DeleteWorkflowToolName:
			return resolver.manageTask(callCtx, turn, call)
		default:
			return nil, agentruntime.ErrInvalidRuntimeTool
		}
	})
	tools, err := agentruntime.NewRuntimeTools(definitions, executor)
	prompt := "复杂任务需要形成可验收交付时，应选择 Workflow。Git 连接由平台按仓库地址和当前用户授权自动解析，不得询问用户 Git Connector ID 或 API 地址。缺少 Git 授权时，引导用户到当前 Workspace 的连接器页面完成授权。创建任务会先检查个人模型 API Key 和 Git 连接；返回 requires_configuration 表示尚未创建 Task，必须向用户展示缺失项及 configurationLink，引导用户完成配置后再用 start_workflow 继续同一 proposal，不得反复创建任务、索要或代填 API Key，也不得回退到平台凭据。prepare_workflow 和 start_workflow 只用于用户已授权的实际任务目标，禁止为确认工具、模型或执行环境可用性创建占位、诊断或测试任务。查询已有提案和任务状态时使用只读 get_workflow 或 workspace_tasks；查询结果只能证明返回的状态，不能证明尚未执行的模型调用或任务可成功运行。没有足够的只读证据时如实说明未验证，不得通过启动虚假任务补证据。prepare_workflow 不是只读预检，返回 applied 后已经创建真实 Task，不能将它当作稍后可用完整计划替换的占位。先调查仓库事实并形成可读计划。Workflow 统一在云 Sandbox 执行；省略 executionTarget 时使用 sandbox_pool。本机执行已停用，不得创建本机提案。执行环境默认值不改变启动审批。prepare_workflow 生成包含目标和可读计划的受治理提案；计划预览不是冻结 DAG。default 工作模式且当前 ActionMode 为 automatic 时，prepare_workflow 会直接返回 applied 并启动任务；其他 ActionMode 等待用户批准。plan 工作模式永不执行，只返回待确认计划。用户在后续 default Turn 明确批准同会话旧计划时，优先用 start_workflow 启动已有 proposal，禁止重复 prepare。只有提案状态为 applied 才能声称已启动；实际 Task 与 WorkNode 状态必须调用 get_workflow 查询。"
	if len(resolver.managementDefinitions()) > 0 {
		prompt += " 用户明确要求取消或删除指定 Task 时，使用 cancel_workflow 或 delete_workflow，不要声称没有管理能力。取消只表示请求已受理，不代表执行已退出；删除成功才表示任务已删除，删除也会清理关联执行资源和文件，不能撤销。仅取消时不得擅自删除。plan_only 或 requires_approval 都表示尚未执行，按工具返回的管理链接完成现有 UI 审批；不得更改授权模式或传入 confirmed 绕过审批。"
	}
	return tools, prompt, err
}

func (resolver *WorkflowProposalTools) prepare(ctx context.Context, principal iam.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	var input PrepareWorkflowInput
	if decodeStrict(raw, &input) != nil || strings.TrimSpace(input.WorkspaceID) != turn.WorkspaceID {
		return nil, ErrInvalid
	}
	normalizePrepareWorkflowInput(&input)
	if input.Title == "" || input.Goal == "" || input.Repository == "" || input.BaseBranch == "" || input.Plan == "" || len(input.Title) > 200 || len(input.Goal) > 16<<10 || len(input.Plan) > 48<<10 {
		return nil, ErrInvalid
	}
	// 云 Sandbox 是唯一新任务目标；旧本机意图不能静默转换。
	target := input.ExecutionTarget
	if target.Kind == "" && target.MachineID == "" {
		target.Kind = taskcontract.ExecutionSandboxPool
	}
	if target.Validate() != nil || target.IsLocal() {
		return nil, ErrInvalid
	}
	request := taskcontract.CreateRequest{
		WorkspaceID: turn.WorkspaceID, Title: input.Title,
		FlowID:      "intelligent",
		FlowVersion: "auto",
		Repository:  input.Repository, BaseBranch: input.BaseBranch,
		ModelRef:        input.ModelRef,
		ExecutionTarget: target,
		Documents:       []taskcontract.TaskDocument{{Kind: "markdown", Role: "primary", Title: "Workflow goal and plan preview", Source: "inline", Version: "1", Content: workflowDocument(input.Goal, input.Plan)}},
	}
	if err := resolver.resolveWorkflowModel(ctx, principal, turn, &request); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	summary := input.Title + " · 平台 · " + request.ModelRef.Model
	proposal, err := resolver.config.Proposals.proposeWorkflow(ctx, ProposeActionRequest{ConversationID: turn.ConversationID, TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, UserID: turn.UserID, Kind: ActionTaskCreate, Summary: summary, Payload: payload})
	if err != nil {
		return nil, err
	}
	return resolver.maybeExecute(ctx, principal, turn, proposal)
}

func (resolver *WorkflowProposalTools) start(ctx context.Context, principal iam.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	proposal, err := resolver.boundProposal(ctx, principal, turn, raw)
	if err != nil {
		return nil, err
	}
	return resolver.maybeExecute(ctx, principal, turn, proposal)
}

func (resolver *WorkflowProposalTools) maybeExecute(ctx context.Context, principal iam.Principal, turn Turn, proposal ActionProposal) (json.RawMessage, error) {
	if proposal.Status == ProposalApplied {
		return marshalWorkflowOutput(turn, proposal, false)
	}
	target, err := workflowProposalTarget(proposal)
	if err != nil || target.IsLocal() {
		return nil, ErrCapabilityUnavailable
	}
	if turn.WorkMode == WorkModePlan {
		return marshalWorkflowOutput(turn, proposal, true)
	}
	settings, err := resolver.config.ActionModes.SettingsForTurn(ctx, turn.UserID, turn.WorkspaceID, turn.ConversationID, turn.ID)
	if err != nil {
		return nil, err
	}
	if settings.EffectiveMode != ActionModeAutomatic {
		return marshalWorkflowOutput(turn, proposal, true)
	}
	applied, err := resolver.config.Proposals.Decide(ctx, principal, DecideProposalRequest{WorkspaceID: turn.WorkspaceID, ProposalID: proposal.ID, Decision: ProposalApprove, ExpectedRevision: proposal.Revision, IdempotencyKey: workflowExecutionKey(proposal.ID)})
	if err != nil {
		return workflowCreationFailure(turn, proposal, err)
	}
	return marshalWorkflowOutput(turn, applied, false)
}

func (resolver *WorkflowProposalTools) get(ctx context.Context, principal iam.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	proposal, err := resolver.boundProposal(ctx, principal, turn, raw)
	if err != nil {
		return nil, err
	}
	target, err := workflowProposalTarget(proposal)
	if err != nil {
		return nil, err
	}
	output := workflowStatusOutput{ProposalID: proposal.ID, ProposalStatus: proposal.Status, ExecutionTarget: target}
	if proposal.Result == nil || proposal.Result.ResourceKind != "task" {
		return json.Marshal(output)
	}
	snapshot, err := resolver.config.Tasks.Snapshot(ctx, turn.WorkspaceID, proposal.Result.ResourceID)
	if err != nil {
		return nil, err
	}
	output.TaskID, output.TaskStatus = snapshot.TaskID, snapshot.Status
	for _, node := range snapshot.WorkNodes {
		output.WorkNodes = append(output.WorkNodes, workflowWorkNodeStatus{ID: node.ID, Title: node.Title, Status: node.Status, Attempt: node.Attempt, Failure: node.Failure})
	}
	return json.Marshal(output)
}

func (resolver *WorkflowProposalTools) boundProposal(ctx context.Context, principal iam.Principal, turn Turn, raw json.RawMessage) (ActionProposal, error) {
	var input struct {
		WorkspaceID string `json:"workspaceId"`
		ProposalID  string `json:"proposalId"`
	}
	if decodeStrict(raw, &input) != nil || strings.TrimSpace(input.WorkspaceID) != turn.WorkspaceID || strings.TrimSpace(input.ProposalID) == "" {
		return ActionProposal{}, ErrInvalid
	}
	proposal, err := resolver.config.Proposals.Get(ctx, principal, turn.WorkspaceID, input.ProposalID)
	if err != nil {
		return ActionProposal{}, err
	}
	if proposal.Kind != ActionTaskCreate || proposal.ConversationID != turn.ConversationID || proposal.UserID != turn.UserID {
		return ActionProposal{}, ErrForbidden
	}
	return proposal, nil
}

func (service *ProposalService) proposeWorkflow(ctx context.Context, request ProposeActionRequest) (ActionProposal, error) {
	if service == nil || len(request.Payload) == 0 || len(request.Payload) > 64<<10 || !validTaskCreatePayload(request.Payload, request.WorkspaceID) {
		return ActionProposal{}, ErrInvalid
	}
	var createRequest taskcontract.CreateRequest
	if decodeStrict(request.Payload, &createRequest) != nil {
		return ActionProposal{}, ErrInvalid
	}
	canonicalPayload, err := json.Marshal(createRequest)
	if err != nil || len(canonicalPayload) > 64<<10 {
		return ActionProposal{}, ErrInvalid
	}
	request.Payload = canonicalPayload
	digest := sha256.Sum256(append([]byte(request.TurnID+"\x00"), canonicalPayload...))
	id := "agent-workflow-proposal-" + hex.EncodeToString(digest[:16])
	now := service.now().UTC()
	created, err := service.repository.CreateProposal(ctx, ActionProposal{ID: id, ConversationID: request.ConversationID, TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, Kind: ActionTaskCreate, Summary: request.Summary, Payload: cloneJSON(canonicalPayload), Status: ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now})
	if err == nil {
		return created, nil
	}
	existing, getErr := service.repository.GetProposal(ctx, request.UserID, request.WorkspaceID, id)
	if getErr != nil {
		return ActionProposal{}, err
	}
	if existing.ConversationID != request.ConversationID || existing.TurnID != request.TurnID || existing.Kind != request.Kind || !sameTaskCreatePayload(existing.Payload, canonicalPayload) {
		return ActionProposal{}, ErrIdempotencyConflict
	}
	return existing, nil
}

func sameTaskCreatePayload(left, right json.RawMessage) bool {
	var leftRequest, rightRequest taskcontract.CreateRequest
	return decodeStrict(left, &leftRequest) == nil && decodeStrict(right, &rightRequest) == nil && reflect.DeepEqual(leftRequest, rightRequest)
}

func validTaskCreatePayload(payload json.RawMessage, workspaceID string) bool {
	var request taskcontract.CreateRequest
	if decodeStrict(payload, &request) != nil {
		return false
	}
	return request.WorkspaceID == workspaceID && request.ExecutionTarget.Validate() == nil && strings.TrimSpace(request.Title) != "" && strings.TrimSpace(request.Repository) != "" && strings.TrimSpace(request.BaseBranch) != "" && validWorkflowModel(request) &&
		request.CreatedByUserID == "" && request.IdempotencyKey == "" && request.ProjectID == "" && request.FlowID == "intelligent" && request.FlowVersion == "auto" && request.FlowInputs == nil && len(request.WorkItems) == 0 && len(request.KnowledgeBaseIDs) == 0 && request.RuntimeClass == "" && request.RuntimeSize == "" && request.ArtifactConfiguration == nil && request.WorkloadID == "" &&
		len(request.Documents) == 1 && request.Documents[0].Kind == "markdown" && request.Documents[0].Role == "primary" && request.Documents[0].Source == "inline" && request.Documents[0].Version == "1" && request.Documents[0].URI == "" && strings.TrimSpace(request.Documents[0].Content) != ""
}

func decodeStrict(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}

func normalizePrepareWorkflowInput(input *PrepareWorkflowInput) {
	input.Title = strings.TrimSpace(input.Title)
	input.Goal = strings.TrimSpace(input.Goal)
	input.Repository = strings.TrimSpace(input.Repository)
	input.BaseBranch = strings.TrimSpace(input.BaseBranch)
	input.Plan = strings.TrimSpace(input.Plan)
}

func workflowDocument(goal, plan string) string {
	return "# 任务目标\n\n" + goal + "\n\n# 计划预览\n\n" + plan + "\n\n> 此内容是供用户确认的可读计划预览。Workflow 启动后，Task Planner 才会生成可执行 DAG。"
}

func workflowExecutionKey(proposalID string) string { return "workspace-agent-proposal:" + proposalID }

func marshalWorkflowOutput(turn Turn, proposal ActionProposal, requiresApproval bool) (json.RawMessage, error) {
	target, err := workflowProposalTarget(proposal)
	if err != nil {
		return nil, err
	}
	output := workflowProposalOutput{ProposalID: proposal.ID, Status: proposal.Status, RequiresApproval: requiresApproval, PlanPreview: turn.WorkMode == WorkModePlan, ExecutionTarget: target}
	if proposal.Result != nil {
		output.TaskID, output.Link = proposal.Result.ResourceID, proposal.Result.Link
	}
	return json.Marshal(output)
}

func workflowProposalTarget(proposal ActionProposal) (taskcontract.ExecutionTarget, error) {
	var request taskcontract.CreateRequest
	if decodeStrict(proposal.Payload, &request) != nil || request.ExecutionTarget.Validate() != nil {
		return taskcontract.ExecutionTarget{}, ErrInvalid
	}
	if request.ExecutionTarget.Kind == "" {
		return taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionSandboxPool}, nil
	}
	return request.ExecutionTarget, nil
}

const prepareWorkflowInputSchema = `{"type":"object","required":["title","goal","repository","baseBranch","plan"],"properties":{"title":{"type":"string","minLength":1,"maxLength":200},"goal":{"type":"string","minLength":1,"maxLength":16384},"repository":{"type":"string","minLength":1},"baseBranch":{"type":"string","minLength":1},"plan":{"type":"string","minLength":1,"maxLength":49152},"executionTarget":{"type":"object","required":["kind"],"properties":{"kind":{"const":"sandbox_pool"}},"additionalProperties":false},"modelRef":{"type":"object","required":["gatewayId","model"],"properties":{"gatewayId":{"type":"string","minLength":1},"model":{"type":"string","minLength":1}},"additionalProperties":false}},"additionalProperties":false}`

const prepareWorkflowOutputSchema = workflowProposalOutputSchema

const workflowProposalReferenceSchema = `{"type":"object","required":["proposalId"],"properties":{"proposalId":{"type":"string","minLength":1}},"additionalProperties":false}`

// MCP 客户端要求根类型显式为 object，不能只从 oneOf 分支推断。
const workflowProposalOutputSchema = `{"type":"object","oneOf":[` + workflowReadyOutputSchema + `,` + workflowConfigurationOutputSchema + `]}`
const workflowReadyOutputSchema = `{"type":"object","required":["proposalId","status","requiresApproval","planPreview","executionTarget"],"properties":{"proposalId":{"type":"string"},"status":{"type":"string"},"taskId":{"type":"string"},"link":{"type":"string"},"requiresApproval":{"type":"boolean"},"planPreview":{"type":"boolean"},"executionTarget":{"type":"object"}},"additionalProperties":false}`
const workflowStatusOutputSchema = `{"type":"object","required":["proposalId","proposalStatus","executionTarget"],"properties":{"proposalId":{"type":"string"},"proposalStatus":{"type":"string"},"taskId":{"type":"string"},"taskStatus":{"type":"string"},"executionTarget":{"type":"object"},"workNodes":{"type":"array","items":{"type":"object","required":["id","title","status","attempt"],"properties":{"id":{"type":"string"},"title":{"type":"string"},"status":{"type":"string"},"attempt":{"type":"integer"},"failure":{"type":"string"}},"additionalProperties":false}}},"additionalProperties":false}`
