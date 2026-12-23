package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type ActionKind string

const (
	ActionTaskCreate                   ActionKind = "task.create"
	ActionDevelopmentEnvironmentCreate ActionKind = "development_environment.create"
	ActionEmployeeCreate               ActionKind = "employee.create"
)

type ProposalStatus string

const (
	ProposalPending  ProposalStatus = "pending"
	ProposalApproved ProposalStatus = "approved"
	ProposalRejected ProposalStatus = "rejected"
	ProposalApplied  ProposalStatus = "applied"
)

type ProposalDecision string

const (
	ProposalApprove ProposalDecision = "approve"
	ProposalReject  ProposalDecision = "reject"
)

type ActionResult struct {
	ResourceKind string          `json:"resourceKind"`
	ResourceID   string          `json:"resourceId"`
	Link         string          `json:"link,omitempty"`
	Receipt      json.RawMessage `json:"receipt,omitempty"`
}

type ActionProposal struct {
	ID             string           `json:"id"`
	ConversationID string           `json:"conversationId"`
	TurnID         string           `json:"turnId"`
	WorkspaceID    string           `json:"workspaceId"`
	UserID         string           `json:"userId"`
	Kind           ActionKind       `json:"kind"`
	Summary        string           `json:"summary"`
	Payload        json.RawMessage  `json:"payload"`
	Status         ProposalStatus   `json:"status"`
	Revision       uint64           `json:"revision"`
	DecisionKey    string           `json:"-"`
	Decision       ProposalDecision `json:"decision,omitempty"`
	Result         *ActionResult    `json:"result,omitempty"`
	CreatedAt      time.Time        `json:"createdAt"`
	UpdatedAt      time.Time        `json:"updatedAt"`
	DecidedAt      *time.Time       `json:"decidedAt,omitempty"`
	AppliedAt      *time.Time       `json:"appliedAt,omitempty"`
}

type ProposeActionRequest struct {
	ConversationID string
	TurnID         string
	WorkspaceID    string
	UserID         string
	Kind           ActionKind
	Summary        string
	Payload        json.RawMessage
}

type DecideProposalRequest struct {
	WorkspaceID      string           `json:"workspaceId"`
	ProposalID       string           `json:"proposalId"`
	Decision         ProposalDecision `json:"decision"`
	ExpectedRevision uint64           `json:"expectedRevision"`
	IdempotencyKey   string           `json:"idempotencyKey"`
}

type CompleteActionFormRequest struct {
	WorkspaceID      string       `json:"workspaceId"`
	ProposalID       string       `json:"proposalId"`
	ExpectedRevision uint64       `json:"expectedRevision"`
	IdempotencyKey   string       `json:"idempotencyKey"`
	Result           ActionResult `json:"result"`
}

type ActionExecutionRequest struct {
	ConversationID string
	ProposalID     string
	WorkspaceID    string
	UserID         string
	Principal      identity.Principal
	Kind           ActionKind
	Payload        json.RawMessage
	IdempotencyKey string
}

type ActionExecutor interface {
	Execute(context.Context, ActionExecutionRequest) (ActionResult, error)
}

type ActionReceiptVerifier interface {
	VerifyActionReceipt(context.Context, identity.Principal, ActionProposal, ActionResult) (ActionResult, error)
}

// EmployeeCapabilityValidator 用调用时的 Principal 和 Workspace 重新验证员工提案
// 引用的 Skill/MCP。实现必须拒绝伪造、不可见、未发布、已下架或已弃用的引用。
type EmployeeCapabilityValidator interface {
	ValidateEmployeeCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error
}

type ActionReceiptVerifierFunc func(context.Context, identity.Principal, ActionProposal, ActionResult) (ActionResult, error)

func (verify ActionReceiptVerifierFunc) VerifyActionReceipt(ctx context.Context, principal identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	return verify(ctx, principal, proposal, result)
}

type ProposalRepository interface {
	CreateProposal(context.Context, ActionProposal) (ActionProposal, error)
	GetProposal(context.Context, string, string, string) (ActionProposal, error)
	DecideProposal(context.Context, string, string, string, ProposalDecision, uint64, string, time.Time) (ActionProposal, bool, error)
	CompleteProposal(context.Context, string, string, ActionResult, time.Time) (ActionProposal, error)
}

type ProposalService struct {
	repository         ProposalRepository
	receiptVerifier    ActionReceiptVerifier
	employeeCapability EmployeeCapabilityValidator
	actionExecutor     ActionExecutor
	assetPublisher     ActionExecutor
	now                func() time.Time
}

const ProposalTaskProviderName = "prepare_development_environment_create__v1"

// ProposalEmployeeProviderName 是 employee.create 表单工具交给运行时的名称。
const ProposalEmployeeProviderName = "prepare_employee_create__v1"

type ProposalTaskInput struct {
	Summary         string `json:"summary"`
	Name            string `json:"name"`
	Size            string `json:"size,omitempty"`
	ImageTemplateID string `json:"imageTemplateId,omitempty"`
}

// AuthorizedProposalTool is bound by the Worker to one owned Turn. Calling it
// only persists an ActionProposal; it cannot reach ActionExecutor.Decide.
type AuthorizedProposalTool struct {
	service        *ProposalService
	conversationID string
	turnID         string
	workspaceID    string
	userID         string
}

func NewAuthorizedProposalTool(service *ProposalService, conversationID, turnID, workspaceID, userID string) (*AuthorizedProposalTool, error) {
	if service == nil || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(turnID) == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(userID) == "" {
		return nil, ErrInvalid
	}
	return &AuthorizedProposalTool{service: service, conversationID: conversationID, turnID: turnID, workspaceID: workspaceID, userID: userID}, nil
}

func (tool *AuthorizedProposalTool) Propose(ctx context.Context, input ProposalTaskInput) (ActionProposal, error) {
	if tool == nil || tool.service == nil || strings.TrimSpace(input.Summary) == "" || strings.TrimSpace(input.Name) == "" {
		return ActionProposal{}, ErrInvalid
	}
	payload := map[string]any{"workspaceId": tool.workspaceID, "name": strings.TrimSpace(input.Name)}
	if value := strings.TrimSpace(input.Size); value != "" {
		payload["size"] = value
	}
	if value := strings.TrimSpace(input.ImageTemplateID); value != "" {
		payload["imageTemplateId"] = value
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ActionProposal{}, ErrInvalid
	}
	return tool.service.Propose(ctx, ProposeActionRequest{ConversationID: tool.conversationID, TurnID: tool.turnID, WorkspaceID: tool.workspaceID, UserID: tool.userID, Kind: ActionDevelopmentEnvironmentCreate, Summary: input.Summary, Payload: encoded})
}

func NewProposalService(repository ProposalRepository) (*ProposalService, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &ProposalService{repository: repository, now: time.Now}, nil
}

func (service *ProposalService) SetActionReceiptVerifier(verifier ActionReceiptVerifier) error {
	if service == nil || verifier == nil {
		return ErrInvalid
	}
	service.receiptVerifier = verifier
	return nil
}

// SetEmployeeCapabilityValidator 配置员工创建提案的能力引用重验器。未配置时
// 带能力引用的提案会被拒绝，避免在没有实时授权检查的情况下保存引用。
func (service *ProposalService) SetEmployeeCapabilityValidator(validator EmployeeCapabilityValidator) error {
	if service == nil || validator == nil {
		return ErrInvalid
	}
	service.employeeCapability = validator
	return nil
}

// SetActionExecutor 配置只供已批准 task.create 提案使用的受治理执行器。
// 开发环境表单继续使用原有回执合同，不能通过该入口执行平台命令。
func (service *ProposalService) SetActionExecutor(executor ActionExecutor) error {
	if service == nil || executor == nil {
		return ErrInvalid
	}
	service.actionExecutor = executor
	return nil
}

func (service *ProposalService) Propose(ctx context.Context, request ProposeActionRequest) (ActionProposal, error) {
	request.ConversationID, request.TurnID = strings.TrimSpace(request.ConversationID), strings.TrimSpace(request.TurnID)
	request.WorkspaceID, request.UserID, request.Summary = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.UserID), strings.TrimSpace(request.Summary)
	validPayload := request.Kind == ActionDevelopmentEnvironmentCreate && validDevelopmentEnvironmentFormPayload(request.Payload, request.WorkspaceID) || request.Kind == ActionEmployeeCreate && validEmployeeFormPayload(request.Payload, request.WorkspaceID) || request.Kind == ActionTaskCreate && validTaskCreatePayload(request.Payload, request.WorkspaceID) || request.Kind == ActionAssetPublish && validAssetPublishPayload(request.Payload) || request.Kind == ActionSkybotScheduleUpsert && validSkybotScheduleProposalPayload(request.Payload, request.WorkspaceID)
	maxPayloadBytes := 96 << 10
	if request.Kind == ActionEmployeeCreate {
		maxPayloadBytes = employeeProposalPayloadMaxBytes
	}
	if request.ConversationID == "" || request.TurnID == "" || request.WorkspaceID == "" || request.UserID == "" || request.Summary == "" || len(request.Summary) > 1000 || len(request.Payload) == 0 || len(request.Payload) > maxPayloadBytes || !validPayload {
		return ActionProposal{}, ErrInvalid
	}
	if request.Kind == ActionEmployeeCreate {
		if err := service.validateEmployeeCapabilities(ctx, request); err != nil {
			return ActionProposal{}, err
		}
	}
	if request.Kind == ActionAssetPublish {
		return service.proposeAssetPublish(ctx, request)
	}
	id, err := newID("agent-proposal-")
	if err != nil {
		return ActionProposal{}, err
	}
	now := service.now().UTC()
	return service.repository.CreateProposal(ctx, ActionProposal{ID: id, ConversationID: request.ConversationID, TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, Kind: request.Kind, Summary: request.Summary, Payload: cloneJSON(request.Payload), Status: ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now})
}

// validateEmployeeCapabilities 只对显式携带的能力引用执行实时授权。空引用保持
// 缺省语义，不改变用户在表单里已经选择的能力。
func (service *ProposalService) validateEmployeeCapabilities(ctx context.Context, request ProposeActionRequest) error {
	refs := employeeCapabilityRefsFromPayload(request.Payload)
	if len(refs) == 0 {
		return nil
	}
	if service.employeeCapability == nil {
		return ErrInvalid
	}
	principal, err := employeeCapabilityPrincipal(ctx, request)
	if err != nil {
		return err
	}
	references := make([]assetlibrary.ManagedCapabilityReference, 0, len(refs))
	for _, ref := range refs {
		references = append(references, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return mapEmployeeCapabilityValidationError(service.employeeCapability.ValidateEmployeeCapabilities(ctx, principal, request.WorkspaceID, references))
}

func employeeCapabilityPrincipal(ctx context.Context, request ProposeActionRequest) (identity.Principal, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || principal.SubjectID != request.UserID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return identity.Principal{}, ErrForbidden
	}
	return principal, nil
}

func mapEmployeeCapabilityValidationError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrForbidden) {
		return ErrForbidden
	}
	if errors.Is(err, ErrInvalid) {
		return ErrInvalid
	}
	return fmt.Errorf("validate employee capabilities: %w", err)
}

func validDevelopmentEnvironmentFormPayload(payload json.RawMessage, workspaceID string) bool {
	if !agentruntime.ValidToolSchema(payload) {
		return false
	}
	var request struct {
		WorkspaceID     string `json:"workspaceId"`
		Name            string `json:"name"`
		Size            string `json:"size,omitempty"`
		ImageTemplateID string `json:"imageTemplateId,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	return request.WorkspaceID == workspaceID && strings.TrimSpace(request.Name) != "" && len(request.Name) <= 63
}

func (service *ProposalService) Decide(ctx context.Context, principal identity.Principal, request DecideProposalRequest) (ActionProposal, error) {
	request.WorkspaceID, request.ProposalID, request.IdempotencyKey = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProposalID), strings.TrimSpace(request.IdempotencyKey)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ActionProposal{}, ErrForbidden
	}
	if request.ProposalID == "" || request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 || request.ExpectedRevision == 0 || request.Decision != ProposalReject && request.Decision != ProposalApprove {
		return ActionProposal{}, ErrInvalid
	}
	current, err := service.repository.GetProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID)
	if err != nil {
		return ActionProposal{}, err
	}
	if request.Decision == ProposalApprove && current.Kind != ActionTaskCreate && current.Kind != ActionAssetPublish {
		return ActionProposal{}, ErrInvalid
	}
	if request.Decision == ProposalReject {
		proposal, _, decideErr := service.repository.DecideProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID, request.Decision, request.ExpectedRevision, request.IdempotencyKey, service.now().UTC())
		return proposal, decideErr
	}
	executor := service.actionExecutor
	if current.Kind == ActionAssetPublish {
		executor = service.assetPublisher
	}
	if executor == nil {
		return ActionProposal{}, ErrInvalid
	}
	// 批准与任务创建使用服务端派生的稳定键；即使调用方丢失响应，UI 或工具重试
	// 仍会恢复同一提案，不会创建第二个 Task。
	executionKey := workflowExecutionKey(current.ID)
	now := service.now().UTC()
	approved, execute, err := service.repository.DecideProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID, request.Decision, request.ExpectedRevision, executionKey, now)
	if err != nil || !execute {
		return approved, err
	}
	result, err := executor.Execute(ctx, ActionExecutionRequest{ConversationID: approved.ConversationID, ProposalID: approved.ID, WorkspaceID: approved.WorkspaceID, UserID: approved.UserID, Principal: principal, Kind: approved.Kind, Payload: approved.Payload, IdempotencyKey: executionKey})
	if err != nil {
		return approved, err
	}
	completed, err := service.repository.CompleteProposal(ctx, approved.ID, executionKey, result, service.now().UTC())
	if errors.Is(err, ErrConflict) {
		return service.repository.GetProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID)
	}
	return completed, err
}

func (service *ProposalService) Get(ctx context.Context, principal identity.Principal, workspaceID, proposalID string) (ActionProposal, error) {
	workspaceID, proposalID = strings.TrimSpace(workspaceID), strings.TrimSpace(proposalID)
	if service == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ActionProposal{}, ErrForbidden
	}
	if proposalID == "" {
		return ActionProposal{}, ErrInvalid
	}
	return service.repository.GetProposal(ctx, principal.SubjectID, workspaceID, proposalID)
}

// actionFormResourceKinds 列出由用户在 Console 表单中提交的动作及其回执资源种类。
var actionFormResourceKinds = map[ActionKind]string{
	ActionDevelopmentEnvironmentCreate: "development_environment",
	ActionEmployeeCreate:               employeeResourceKind,
	ActionSkybotScheduleUpsert:         skybotScheduleResourceKind,
}

func validActionFormResourceKind(kind ActionKind, resourceKind string) bool {
	if kind == ActionResourceCreate {
		switch resourceKind {
		case "employee", "managed_agent", "skill", "flow", "worknode":
			return true
		}
	}
	if kind == ActionEmployeeCreate && resourceKind == employeeDraftResourceKind {
		return true
	}
	expected, ok := actionFormResourceKinds[kind]
	return ok && resourceKind == expected
}

// CompleteActionForm 记录用户完成表单保存或将员工建议应用到草稿的回执，不执行平台命令。
func (service *ProposalService) CompleteActionForm(ctx context.Context, principal identity.Principal, request CompleteActionFormRequest) (ActionProposal, error) {
	request.WorkspaceID, request.ProposalID, request.IdempotencyKey = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProposalID), strings.TrimSpace(request.IdempotencyKey)
	request.Result.ResourceKind, request.Result.ResourceID, request.Result.Link = strings.TrimSpace(request.Result.ResourceKind), strings.TrimSpace(request.Result.ResourceID), strings.TrimSpace(request.Result.Link)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ActionProposal{}, ErrForbidden
	}
	if request.ProposalID == "" || request.ExpectedRevision == 0 || request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 || request.Result.ResourceID == "" {
		return ActionProposal{}, ErrInvalid
	}
	current, err := service.repository.GetProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID)
	if err != nil {
		return ActionProposal{}, err
	}
	if !validActionFormResourceKind(current.Kind, request.Result.ResourceKind) {
		return ActionProposal{}, ErrInvalid
	}
	if current.Status == ProposalApplied {
		if current.DecisionKey == request.IdempotencyKey && current.Result != nil && current.Result.ResourceKind == request.Result.ResourceKind && current.Result.ResourceID == request.Result.ResourceID {
			return current, nil
		}
		return ActionProposal{}, ErrConflict
	}
	if service.receiptVerifier == nil {
		return ActionProposal{}, ErrInvalid
	}
	request.Result, err = service.receiptVerifier.VerifyActionReceipt(ctx, principal, current, request.Result)
	if err != nil {
		return ActionProposal{}, err
	}
	approved, execute, err := service.repository.DecideProposal(ctx, principal.SubjectID, request.WorkspaceID, request.ProposalID, ProposalApprove, request.ExpectedRevision, request.IdempotencyKey, service.now().UTC())
	if err != nil {
		return approved, err
	}
	if !execute && (approved.Status != ProposalApproved || approved.Decision != ProposalApprove || approved.DecisionKey != request.IdempotencyKey) {
		return approved, ErrConflict
	}
	completed, err := service.repository.CompleteProposal(ctx, approved.ID, request.IdempotencyKey, request.Result, service.now().UTC())
	if err != nil {
		return completed, err
	}
	if completed.Result == nil || completed.Result.ResourceKind != request.Result.ResourceKind || completed.Result.ResourceID != request.Result.ResourceID {
		return ActionProposal{}, ErrConflict
	}
	return completed, nil
}

func cloneJSON(value json.RawMessage) json.RawMessage { return append(json.RawMessage(nil), value...) }
