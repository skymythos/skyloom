package workspaceagent

import (
	"context"
	"strings"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type DeliverUserQuestionRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ConversationID   string `json:"conversationId"`
	QuestionID       string `json:"questionId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	IdempotencyKey   string `json:"idempotencyKey"`
}

type SubmitTurnRequest struct {
	ReferencedMessageID string                         `json:"referencedMessageId,omitempty"`
	ProjectRole         string                         `json:"projectRole,omitempty"`
	ThreadSourceTurnID  string                         `json:"-"`
	MCPSelection        *artifactruntime.Selection     `json:"mcpSelection,omitempty"`
	Thinking            *agentbotv1.ThinkingSelection  `json:"thinking,omitempty"`
	EmployeeID          string                         `json:"employeeId,omitempty"`
	ProjectID           string                         `json:"projectId,omitempty"`
	SkillReferences     []SkillReference               `json:"skillReferences,omitempty"`
	WorkspaceID         string                         `json:"workspaceId"`
	ConversationID      string                         `json:"conversationId,omitempty"`
	Text                string                         `json:"text"`
	IdempotencyKey      string                         `json:"idempotencyKey"`
	ProfileID           string                         `json:"profileId,omitempty"`
	DesignSession       *DesignSession                 `json:"designSession,omitempty"`
	ActionMode          ActionMode                     `json:"actionMode,omitempty"`
	WorkMode            WorkMode                       `json:"workMode,omitempty"`
	ConversationType    ConversationType               `json:"conversationType,omitempty"`
	AssistantFeature    AssistantFeature               `json:"assistantFeature,omitempty"`
	AgentBotID          string                         `json:"agentBotId,omitempty"`
	ModelRef            *ModelRef                      `json:"modelRef,omitempty"`
	ModelSource         string                         `json:"modelSource,omitempty"`
	QuestionResponse    *QuestionResponse              `json:"questionResponse,omitempty"`
	ApprovedToolGrants  []agentbotv1.ApprovedToolGrant `json:"approvedToolGrants,omitempty"`
	RetryTurnID         string                         `json:"retryTurnId,omitempty"`
	RuntimeID           string                         `json:"runtimeId,omitempty"`

	// SuppressMemoryCapture 指示本轮对话跳过原生自动记忆提炼（定时任务默认开启，避免巡检噪音污染个人记忆）。
	SuppressMemoryCapture bool `json:"suppressMemoryCapture,omitempty"`
	FromIMChannel         bool `json:"fromImChannel,omitempty"`

	// UserThreadContinuation 仅由已认证的用户发送入口设置，不接收客户端或模型参数。
	UserThreadContinuation  bool `json:"-"`
	verifiedPersonalBrowser string
	directConsoleUser       string
	scheduledOwner          string
	activePersonalModel     ModelLock
	wakeConversationID      string
	wakeMessageID           string
	failedWakeSourceID      string
	bypassSandboxWake       bool
}

// ModelRef identifies one model in the platform LLM Gateway catalog. Agent
// Sessions may choose it per Turn; Platform Assistant conversations cannot.
type ModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}

type selectedModelLocker interface {
	LockModel(context.Context, ModelRef, string) (ModelLock, error)
}

// protocolModelLocker 为既有原生会话验证固定协议，并冻结当前目录与个人凭据。
// 普通模型解析器不必实现此扩展，新会话仍走原有选择入口。
type protocolModelLocker interface {
	LockModelForProtocol(context.Context, ModelRef, string, runnerv1.ModelProtocol) (ModelLock, error)
}

type runtimeDefaultModelLocker interface {
	LockDefaultForRuntime(context.Context, string) (ModelLock, error)
}

type availableModelLister interface {
	ListAvailableModels(context.Context, ConversationType, string) (AvailableModels, error)
}

type AvailableModel struct {
	ModelID     string   `json:"modelId,omitempty"`
	IconBrand   string   `json:"iconBrand,omitempty"`
	ModelRef    ModelRef `json:"modelRef"`
	DisplayName string   `json:"displayName"`
}

type AvailableModels struct {
	Models          []AvailableModel `json:"models"`
	DefaultModelRef *ModelRef        `json:"defaultModelRef,omitempty"`
}

type AgentSessionSelection struct {
	AgentBotID string
	Revision   uint64
}

type AgentSessionResolver interface {
	ResolveAgentSession(context.Context, identity.Principal, string, string) (AgentSessionSelection, error)
}

// FusionBotAgentID 是平台固定的 Main。它必须与 collaborationrun.FusionBotAgentID 相同。
const FusionBotAgentID = "assistant"

// BuiltinAgentSessionResolver exposes only the platform-owned Assistant role.
// Role Agents live behind their explicit join lifecycle and must not be
// selected merely because an external transport supplied an arbitrary ID.
type BuiltinAgentSessionResolver struct{}

func (BuiltinAgentSessionResolver) ResolveAgentSession(_ context.Context, _ identity.Principal, _ string, agentBotID string) (AgentSessionSelection, error) {
	if strings.TrimSpace(agentBotID) != FusionBotAgentID {
		return AgentSessionSelection{}, ErrNotFound
	}
	return AgentSessionSelection{AgentBotID: FusionBotAgentID, Revision: 1}, nil
}

type DesignSessionAuthorizer interface {
	AuthorizeDesignSession(context.Context, identity.Principal, string, DesignSession) (DesignSession, error)
}

type CancelTurnRequest struct {
	WorkspaceID           string `json:"workspaceId"`
	ConversationID        string `json:"conversationId"`
	TurnID                string `json:"turnId"`
	ExpectedRevision      uint64 `json:"expectedRevision"`
	CollaborationRootID   string `json:"collaborationRootId,omitempty"`
	CollaborationRevision int64  `json:"collaborationRevision,omitempty"`
}

type RenameConversationRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	Title          string `json:"title"`
}

type DeleteConversationRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
}

type PrepareConversationRequest struct {
	ProjectRole      string                                      `json:"projectRole,omitempty"`
	Repositories     []agentconversationv1.RepositoryBinding     `json:"repositories,omitempty"`
	LocalDirectories []agentconversationv1.LocalDirectoryBinding `json:"localDirectories,omitempty"`
	// LocalCLI 来自服务器验证过的执行选择；公共 JSON 不接受此字段。
	LocalCLI       *executionmanifest.LocalCLISelection `json:"-"`
	ProjectID      string                               `json:"projectId,omitempty"`
	WorkspaceID    string                               `json:"workspaceId"`
	IdempotencyKey string                               `json:"idempotencyKey"`
	RuntimeID      string                               `json:"runtimeId,omitempty"`
	ActionMode     ActionMode                           `json:"actionMode,omitempty"`
}

type Application struct {
	sandboxSubscriptions sandboxSubscriptionStatus
	SandboxDiagnostics   SandboxDiagnosticDelegator
	toolPolicy           AgentToolPolicy
	// DispatchRootAdmission 为正式项目派发登记可信主工作；Plan 不调用，缺省不改变已有准入要求。
	DispatchRootAdmission         func(context.Context, identity.Principal, Turn, string) error
	dispatches                    ProjectDispatchRepository
	dispatchPrincipals            ProjectDispatchPrincipalResolver
	ResolveProjectDispatchMachine func(context.Context, string, string, string, string) (string, error)
	selectedMCP                   SelectedMCPResolver
	installedCapabilities         InstalledCapabilitiesResolver
	memberMCPAccess               MemberMCPUsageAuthorizer
	// 专业员工仍由 Root 主导协作；此端口冻结精确员工/发布身份，不让专业员工成为 Main。
	ResolveEmployeeAssignment func(context.Context, identity.Principal, string, string, string) (EmployeeAssignment, error)
	// HandleCollaborationBatch 可由专属入口接管结果；返回 true 时不唤醒 Web 主 Agent。
	IsSharedConversation     func(context.Context, identity.Principal, string, string) (bool, error)
	HandleCollaborationBatch func(context.Context, identity.Principal, agentconversationv1.CollaborationBatch) (bool, error)
	groupMemories            GroupMemoryService
	instructions             InstructionResolver
	ValidateRuntimeTarget    func(context.Context, identity.Principal, string, string, string) error
	ValidateProjectTarget    func(context.Context, identity.Principal, string, string) error
	skills                   SkillReferenceResolver
	turns                    *Service
	contexts                 *ContextAssembler
	proposals                *ProposalService
	models                   ModelResolver
	designSessions           DesignSessionAuthorizer
	actionModes              *ActionModeService
	executionPreferences     ExecutionPreferenceRepository
	workspace                ConversationWorkspaceService
	agentSessions            AgentSessionResolver
	repositoryCredentials    RepositoryCloneCredentialResolver
	repositoryCloneJobs      RepositoryCloneJobRepository
	cloneProfiles            CloneProfileReader
	sidecar                  *SidecarConfig
	composerPredictions      *composerPredictions
	localPermissions         LocalPermissionResponder
	sandboxCoordinator       SandboxEnvironmentCoordinator
	wakeStore                wakeIntakeStorage
	wakeTrigger              func()
	localConnector           LocalConnectorBridge
	authWaits                AuthorizationWaitStore
	authPrincipals           PrincipalResolver
}

func (a *Application) SetAgentSessionResolver(resolver AgentSessionResolver) error {
	if a == nil || resolver == nil {
		return ErrInvalid
	}
	a.agentSessions = resolver
	return nil
}

func (a *Application) ValidateAgentSession(ctx context.Context, principal identity.Principal, workspaceID, agentBotID string) (AgentSessionSelection, error) {
	workspaceID, agentBotID = strings.TrimSpace(workspaceID), strings.TrimSpace(agentBotID)
	if a == nil || a.agentSessions == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AgentSessionSelection{}, ErrForbidden
	}
	if agentBotID == "" {
		return AgentSessionSelection{}, ErrInvalid
	}
	return a.agentSessions.ResolveAgentSession(ctx, principal, workspaceID, agentBotID)
}

func (a *Application) ListAvailableModels(ctx context.Context, principal identity.Principal, workspaceID string, conversationType ConversationType, runtimeID string) (AvailableModels, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AvailableModels{}, ErrForbidden
	}
	if !ValidConversationType(conversationType) {
		return AvailableModels{}, ErrInvalid
	}
	lister, ok := a.models.(availableModelLister)
	if !ok {
		return AvailableModels{}, ErrCapabilityUnavailable
	}
	// 后台 IM/员工任务没有 HTTP 中间件；模型目录必须使用上面已授权的调用者。
	scopedCtx := llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, principal), workspaceID)
	return lister.ListAvailableModels(scopedCtx, conversationType, runtimeID)
}

func (a *Application) ListManagedRoleModels(ctx context.Context, principal identity.Principal, workspaceID string) (AvailableModels, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AvailableModels{}, ErrForbidden
	}
	lister, ok := a.models.(interface {
		ListManagedRoleModels(context.Context) (AvailableModels, error)
	})
	if !ok {
		return AvailableModels{}, ErrCapabilityUnavailable
	}
	scopedCtx := llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, principal), workspaceID)
	return lister.ListManagedRoleModels(scopedCtx)
}

func (a *Application) SetActionModeService(service *ActionModeService) error {
	if a == nil || service == nil {
		return ErrInvalid
	}
	a.actionModes = service
	return nil
}

// SetExecutionPreferenceRepository 绑定用户级工作区执行偏好持久化仓储。
func (a *Application) SetExecutionPreferenceRepository(repo ExecutionPreferenceRepository) error {
	if a == nil || repo == nil {
		return ErrInvalid
	}
	a.executionPreferences = repo
	return nil
}

// GetExecutionPreferences 读取当前主体在目标工作区保存的默认 CLI 与按 CLI 索引的模型偏好。
func (a *Application) GetExecutionPreferences(ctx context.Context, principal identity.Principal, workspaceID string) (ExecutionPreferences, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if a == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ExecutionPreferences{}, ErrForbidden
	}
	if a.executionPreferences == nil {
		return ExecutionPreferences{}, nil
	}
	return a.executionPreferences.GetUserExecutionPreferences(ctx, principal.SubjectID, workspaceID)
}

// UpdateExecutionPreferences 校验工作区权限后更新当前主体的默认 CLI 与模型偏好。
func (a *Application) UpdateExecutionPreferences(ctx context.Context, principal identity.Principal, request UpdateExecutionPreferencesRequest) (ExecutionPreferences, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if a == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ExecutionPreferences{}, ErrForbidden
	}
	if a.executionPreferences == nil {
		return ExecutionPreferences{}, ErrCapabilityUnavailable
	}
	return a.executionPreferences.UpdateUserExecutionPreferences(ctx, principal.SubjectID, request)
}

type ConversationWorkspaceService interface {
	Prepare(context.Context, identity.Principal, string, string) (conversationworkspace.Binding, error)
	ListFiles(context.Context, identity.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error)
	ReadFile(context.Context, identity.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error)
	CloneRepository(context.Context, identity.Principal, conversationworkspace.RepositoryCloneRequest, conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error)
}

// conversationRepositoryReviewer is deliberately optional so deployments can
// continue using an older Conversation workspace capability until its runtime
// is upgraded. It also keeps existing workspace implementations source
// compatible with the read-only review addition.
type conversationRepositoryReviewer interface {
	ListRepositories(context.Context, identity.Principal, string, string) (conversationworkspace.RepositoryList, error)
	RepositoryChanges(context.Context, identity.Principal, string, string, string) (conversationworkspace.RepositoryChanges, error)
	RepositoryDiff(context.Context, identity.Principal, string, string, string, string) (conversationworkspace.RepositoryDiff, error)
}

type RepositoryCloneCredentialResolver interface {
	ResolveRepositoryCloneCredential(context.Context, string, string, string) (conversationworkspace.RepositoryCloneCredential, error)
}

func (a *Application) SetConversationWorkspace(workspace ConversationWorkspaceService) error {
	if a == nil || workspace == nil {
		return ErrInvalid
	}
	a.workspace = workspace
	return nil
}

func (a *Application) SetRepositoryCloneCredentialResolver(resolver RepositoryCloneCredentialResolver) error {
	if a == nil || resolver == nil {
		return ErrInvalid
	}
	a.repositoryCredentials = resolver
	return nil
}

func (a *Application) SetDesignSessionAuthorizer(authorizer DesignSessionAuthorizer) error {
	if a == nil || authorizer == nil {
		return ErrInvalid
	}
	a.designSessions = authorizer
	return nil
}

func NewApplication(turns *Service, contexts *ContextAssembler, models ModelResolver, proposals ...*ProposalService) (*Application, error) {
	if turns == nil || contexts == nil || models == nil {
		return nil, ErrInvalid
	}
	var proposalService *ProposalService
	if len(proposals) > 1 {
		return nil, ErrInvalid
	}
	if len(proposals) == 1 {
		proposalService = proposals[0]
	}
	var executionPreferences ExecutionPreferenceRepository
	if repo, ok := turns.repository.(ExecutionPreferenceRepository); ok {
		executionPreferences = repo
	}
	return &Application{turns: turns, contexts: contexts, proposals: proposalService, models: models, executionPreferences: executionPreferences}, nil
}

func (a *Application) DecideProposal(ctx context.Context, principal identity.Principal, request DecideProposalRequest) (ActionProposal, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	if a == nil || a.proposals == nil {
		return ActionProposal{}, ErrInvalid
	}
	current, err := a.proposals.Get(ctx, principal, request.WorkspaceID, request.ProposalID)
	if err != nil {
		return ActionProposal{}, err
	}
	if _, err = a.GetConversation(ctx, principal, request.WorkspaceID, current.ConversationID); err != nil {
		return ActionProposal{}, err
	}
	return a.proposals.Decide(ctx, principal, request)
}

func (a *Application) CompleteActionForm(ctx context.Context, principal identity.Principal, request CompleteActionFormRequest) (ActionProposal, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	if a == nil || a.proposals == nil {
		return ActionProposal{}, ErrInvalid
	}
	current, err := a.proposals.Get(ctx, principal, request.WorkspaceID, request.ProposalID)
	if err != nil {
		return ActionProposal{}, err
	}
	if _, err = a.GetConversation(ctx, principal, request.WorkspaceID, current.ConversationID); err != nil {
		return ActionProposal{}, err
	}
	return a.proposals.CompleteActionForm(ctx, principal, request)
}

func (a *Application) CancelTurn(ctx context.Context, principal identity.Principal, request CancelTurnRequest) (Turn, Event, error) {
	request.WorkspaceID, request.ConversationID, request.TurnID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConversationID), strings.TrimSpace(request.TurnID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Turn{}, Event{}, ErrForbidden
	}
	if a.wakeStore != nil {
		if turn, event, err := a.wakeStore.CancelPendingTurn(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.TurnID, request.ExpectedRevision, time.Now().UTC()); err == nil {
			if a.authWaits != nil {
				_ = a.authWaits.CancelByTurn(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.TurnID)
			}
			return turn, event, nil
		}
	}
	turn, event, err := a.turns.CancelTurn(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.TurnID, request.ExpectedRevision)
	if err == nil && a.authWaits != nil {
		_ = a.authWaits.CancelByTurn(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.TurnID)
	}
	return turn, event, err
}

func (a *Application) SubmitTurn(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (Acceptance, error) {
	ctx, closeScope := withSubmitTurnScopes(ctx)
	defer closeScope()
	fromIM := IsIMChannelTurn(ctx) || (request.bypassSandboxWake && request.FromIMChannel)
	request.FromIMChannel = fromIM
	if fromIM {
		ctx = WithIMChannelTurn(ctx)
	}
	if err := validatePersonalChat(ctx, principal, &request); err != nil {
		return Acceptance{}, err
	}
	if request.ModelSource == PersonalChatModelSource {
		ctx = context.WithValue(ctx, personalChatBrowserKey{}, request.verifiedPersonalBrowser)
	}
	workModeExplicit, requestedConversationID, err := normalizeAndValidateSubmitTurn(principal, &request)
	if err != nil {
		return Acceptance{}, err
	}
	ctx = identity.WithPrincipal(withThreadSource(context.WithValue(ctx, userThreadContinuationKey{}, request.UserThreadContinuation), request.ThreadSourceTurnID), principal)
	if err := validSharedGroupScope(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Acceptance{}, err
	}
	if err := a.restorePlatformAssistantRetry(ctx, principal, &request); err != nil {
		return Acceptance{}, err
	}
	if request.EmployeeID == PlatformAssistantEmployeeID {
		if _, _, shared := SharedGroupAudience(ctx); shared {
			return Acceptance{}, ErrForbidden
		}
	}
	// A transport retry must converge on the already-authorized frozen Turn
	// before re-checking a Draft revision that the first execution may have
	// legitimately advanced.
	existing, err := a.turns.FindAcceptance(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType)
	if err == nil {
		if err := a.replaySubmissionWithWakeFallback(ctx, principal, request, existing, workModeExplicit); err != nil {
			return Acceptance{}, err
		}
		if request.ModelSource == PersonalChatModelSource {
			a.turns.resumePersonalChat(ctx, existing)
		}
		return existing, nil
	}
	if existingWake, handled, replayErr := a.validateColdSandboxReplay(ctx, principal, request, workModeExplicit); handled {
		return existingWake, replayErr
	}
	if wakeErr := a.prepareFailedWakeIntakeRetry(ctx, principal, &request, workModeExplicit); wakeErr != nil {
		return Acceptance{}, wakeErr
	}
	if handled, accepted, coldErr := a.handleColdSandboxSubmission(ctx, principal, request, workModeExplicit, false, err); handled {
		return accepted, coldErr
	}
	var messageReference *agentconversationv1.MessageReference
	if request.ReferencedMessageID != "" || request.RetryTurnID != "" {
		messageReference, err = a.resolveMessageReference(ctx, principal.SubjectID, request)
		if err != nil {
			return Acceptance{}, err
		}
	}
	if request.QuestionResponse != nil {
		if request.ConversationID == "" {
			return Acceptance{}, ErrInvalid
		}
		detail, detailErr := a.turns.GetConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
		if detailErr != nil {
			return Acceptance{}, detailErr
		}
		if len(detail.Turns) > 0 && hasGroupInstruction(detail.Turns[len(detail.Turns)-1].Instructions) {
			if _, shared := sharedGroupContext(ctx); !shared {
				return Acceptance{}, ErrConflict
			}
		}
		question, validationErr := validateQuestionContinuation(detail.Turns, detail.Events, request.QuestionResponse)
		if validationErr != nil {
			// Another request with this exact key may have committed after the
			// optimistic lookup above and advanced the Conversation. Re-read the
			// durable acceptance before reporting the question as superseded.
			concurrent, lookupErr := a.turns.FindAcceptance(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType)
			if lookupErr != nil {
				return Acceptance{}, validationErr
			}
			if replayErr := a.validateConsoleSubmissionReplay(ctx, principal, request, concurrent, workModeExplicit); replayErr != nil {
				return Acceptance{}, replayErr
			}
			return concurrent, nil
		}
		request.Text = questionResponseText(question, request.QuestionResponse)
	}
	if len(request.SkillReferences) > 0 {
		if a.skills == nil {
			return Acceptance{}, ErrCapabilityUnavailable
		}
		request.SkillReferences, err = a.skills.ResolveChatSkills(ctx, principal, request.WorkspaceID, request.SkillReferences)
		if err != nil {
			return Acceptance{}, err
		}
	}
	if request.DesignSession != nil {
		if a.designSessions == nil {
			return Acceptance{}, ErrInvalid
		}
		authorized, authorizeErr := a.designSessions.AuthorizeDesignSession(ctx, principal, request.WorkspaceID, *request.DesignSession)
		if authorizeErr != nil {
			return Acceptance{}, authorizeErr
		}
		request.DesignSession = &authorized
	}
	var selection AgentSessionSelection
	var environmentGeneration, boundEnvironmentGeneration uint64
	var boundModelRef *ModelRef
	var boundModelProtocol runnerv1.ModelProtocol
	var sessionModelProtocol modelconfig.ModelProtocol
	var boundConversation, priorTurns, retrySource = Conversation{}, ([]Turn)(nil), (*Turn)(nil)
	var boundDetail ConversationDetail
	retrySourceIndex := -1
	frozenPersonalModel := request.activePersonalModel
	if request.ConversationID != "" {
		conversation, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, request.ConversationID)
		if err != nil {
			return Acceptance{}, err
		}
		if conversation.WorkspaceID != request.WorkspaceID {
			return Acceptance{}, ErrWorkspaceMismatch
		}
		if request.ProjectID != "" && request.ProjectID != conversation.ProjectID {
			return Acceptance{}, ErrConflict
		}
		request.ProjectID = conversation.ProjectID
		resolvedRole, roleErr := a.resolveBoundProjectRole(ctx, principal, request.ProjectRole, conversation)
		if roleErr != nil {
			return Acceptance{}, roleErr
		}
		request.ProjectRole = resolvedRole
		boundEnvironmentGeneration = conversation.EnvironmentGeneration
		if conversation.Type != request.ConversationType {
			return Acceptance{}, ErrConflict
		}
		if conversation.Type == ConversationTypeAssistantChat && request.RuntimeID != "" {
			return Acceptance{}, ErrInvalid
		}
		if request.AgentBotID != "" && request.AgentBotID != conversation.AgentBotID {
			return Acceptance{}, ErrConflict
		}
		if request.AgentBotID != "" {
			selection = AgentSessionSelection{AgentBotID: conversation.AgentBotID, Revision: conversation.AgentBotRevision}
			environmentGeneration = conversation.EnvironmentGeneration
			if selection.Revision == 0 || environmentGeneration == 0 {
				return Acceptance{}, ErrConflict
			}
		}
		detail, detailErr := a.turns.GetConversationState(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
		if detailErr != nil {
			return Acceptance{}, detailErr
		}
		boundDetail = detail
		boundConversation = detail.Conversation
		priorTurns = detail.Turns
		if err := bindExistingConversationRuntime(&request, &conversation, &boundConversation, len(detail.Turns) == 0); err != nil {
			return Acceptance{}, err
		}
		if request.ConversationType == ConversationTypeAgentSession && len(detail.Turns) > 0 {
			last := detail.Turns[len(detail.Turns)-1]
			if hasGroupInstruction(last.Instructions) {
				if _, shared := sharedGroupContext(ctx); !shared {
					return Acceptance{}, ErrConflict
				}
			}
			if needsSandboxModelSelection(last, request) {
				return Acceptance{}, ErrSandboxModelRequired
			}
			latest := lastNativeChatModel(detail.Turns)
			if request.ModelSource != PersonalChatModelSource && latest.GatewayID != "" && latest.LogicalModel != "" {
				sessionModelProtocol = lastActiveNativeChatProtocol(detail.Conversation, detail.Turns)
				boundModelRef = &ModelRef{GatewayID: latest.GatewayID, Model: latest.LogicalModel}
			}
			if sessionModelProtocol != "" && boundModelRef != nil && (request.ModelRef == nil || *request.ModelRef == *boundModelRef) {
				boundModelProtocol = runnerv1.ModelProtocol(sessionModelProtocol)
			}
			if request.RuntimeID == "" && latest.Protocol != "" {
				if runtime, ok := runtimeForModelProtocol(latest.Protocol); ok {
					request.RuntimeID = runtime
				} else {
					return Acceptance{}, ErrInvalid
				}
			}
		}
		if len(detail.Turns) > 0 {
			request.MCPSelection = mergeConversationMCPSelection(detail.Turns, request.MCPSelection)
		}
		if request.RetryTurnID != "" {
			retrySource, retrySourceIndex = findTurnWithIndex(detail.Turns, request.RetryTurnID)
			if retrySource == nil || !sameRetryModelSource(*retrySource, request) || workModeExplicit && request.WorkMode != normalizedWorkMode(retrySource.WorkMode) {
				return Acceptance{}, ErrConflict
			}
			if llmgateway.IsPersonalProviderGateway(retrySource.Model.GatewayID) || agentbotv1.IsSandboxSubscriptionGateway(retrySource.Model.GatewayID) {
				frozenPersonalModel = retrySource.Model
				request.ModelRef = &ModelRef{GatewayID: retrySource.Model.GatewayID, Model: retrySource.Model.LogicalModel}
			}
			request.WorkMode = normalizedWorkMode(retrySource.WorkMode)
			if !sameRequestedDesignSession(retrySource.DesignSession, request.DesignSession) {
				return Acceptance{}, ErrConflict
			}
			// 重试是同一次失败意图的继续，不能借由新的请求参数切换设计资产。
			// 授权已在此之前针对请求绑定完成；这里恢复源 Turn 的冻结快照，
			// 使重试沿用相同的会话 ID、资产与修订版本。
			request.DesignSession = cloneDesignSession(retrySource.DesignSession)
		}
		// 全局助手随页面切换；授权后的绑定只属于本轮，nil 表示本轮不启用设计工具。
		// 其它会话仍固定原资产，避免改变既有执行入口的权限边界。
		if conversation.Type != ConversationTypeAssistantChat {
			var bound *DesignSession
			for index := len(detail.Turns) - 1; index >= 0; index-- {
				if detail.Turns[index].DesignSession != nil {
					bound = detail.Turns[index].DesignSession
					break
				}
			}
			if bound != nil {
				if request.DesignSession == nil || request.DesignSession.AssetKind != bound.AssetKind || request.DesignSession.AssetName != bound.AssetName {
					return Acceptance{}, ErrWorkspaceMismatch
				}
				request.DesignSession.ID = bound.ID
			} else if request.DesignSession != nil {
				return Acceptance{}, ErrWorkspaceMismatch
			}
		}
	}
	actionMode := request.ActionMode
	if request.ConversationID == "" && actionMode == "" {
		if a.actionModes == nil {
			actionMode = defaultConversationActionMode(request.ConversationType, VersionedActionMode{})
		} else {
			settings, settingsErr := a.actionModes.Settings(ctx, principal.SubjectID, request.WorkspaceID, "")
			if settingsErr != nil {
				return Acceptance{}, settingsErr
			}
			actionMode = defaultConversationActionMode(request.ConversationType, settings.UserDefault)
		}
	}
	// Network retries must reuse the already-frozen Personal Context. Creating
	// another snapshot before checking the durable idempotency record would turn
	// the same request into a false digest conflict.
	if request.ModelRef == nil && boundModelRef != nil {
		request.ModelRef = boundModelRef
	}
	if isSandboxSubscription(request.ModelRef) {
		if err := a.authorizeSandboxSubscription(ctx, principal, request, boundConversation, priorTurns); err != nil {
			return Acceptance{}, err
		}
		request.RuntimeID = resolveSandboxSubscriptionRuntime(request.RuntimeID, boundConversation.RuntimeID, request.ModelRef.GatewayID)
	}
	err = a.authorizePersonalProviderTurn(ctx, principal, request, boundConversation, priorTurns)
	if err != nil {
		return Acceptance{}, err
	}
	runtimePortsConfigured := a.workspace != nil || a.agentSessions != nil || a.ValidateRuntimeTarget != nil
	if request.ConversationType == ConversationTypeAgentSession && request.ConversationID != "" && (boundEnvironmentGeneration > 0 || runtimePortsConfigured) {
		if err := a.checkPreparationWorkspace(ctx, principal, Conversation{ID: request.ConversationID, WorkspaceID: request.WorkspaceID, ProjectRole: request.ProjectRole, ProjectID: request.ProjectID, EnvironmentGeneration: boundEnvironmentGeneration}); err != nil {
			return Acceptance{}, err
		}
	} else if a.ValidateRuntimeTarget != nil && request.ConversationType == ConversationTypeAgentSession {
		if err := a.ValidateRuntimeTarget(ctx, principal, request.WorkspaceID, request.ConversationID, request.ProjectID); err != nil {
			return Acceptance{}, err
		}
	}
	if err := a.requireConversationRepositoriesReady(ctx, principal, request, boundConversation); err != nil {
		return Acceptance{}, err
	}
	createConversation := request.ConversationID == ""
	var preparedConversationID string
	prepareAgentSession := createConversation && request.ConversationType == ConversationTypeAgentSession && (runtimePortsConfigured || request.AgentBotID != "" || request.ProjectID != "")
	if prepareAgentSession {
		if a.agentSessions == nil || a.workspace == nil {
			return Acceptance{}, ErrCapabilityUnavailable
		}
		agentBotID := request.AgentBotID
		if agentBotID == "" {
			agentBotID = FusionBotAgentID
		}
		selection, err = a.agentSessions.ResolveAgentSession(ctx, principal, request.WorkspaceID, agentBotID)
		if err != nil || selection.AgentBotID == "" || selection.Revision == 0 {
			if err != nil {
				return Acceptance{}, err
			}
			return Acceptance{}, ErrInvalid
		}
		if request.wakeConversationID != "" {
			preparedConversationID = request.wakeConversationID
		} else {
			preparedConversationID, err = newID("chat-")
			if err != nil {
				return Acceptance{}, err
			}
		}
		binding, prepareErr := a.prepareProjectWorkspace(ctx, principal, request.WorkspaceID, preparedConversationID, request.ProjectID)
		if prepareErr != nil {
			return a.retryUnavailableAsColdIntake(ctx, principal, request, prepareErr)
		}
		if binding.Path == "" || binding.EnvironmentGeneration == 0 {
			return Acceptance{}, conversationworkspace.ErrUnavailable
		}
		environmentGeneration = binding.EnvironmentGeneration
	} else if createConversation && (request.ProjectID != "" || request.AgentBotID != "") {
		return Acceptance{}, ErrInvalid
	}
	ctx = llmgateway.WithWorkspaceModelScope(ctx, request.WorkspaceID)
	assignment, err := a.resolveTurnEmployeeAssignment(ctx, principal, request)
	if err != nil {
		return Acceptance{}, err
	}
	request.RuntimeID = newConversationRuntime(request, assignment.Root)
	models := a.executionModels(request.ConversationType)
	modelCtx := ctx
	if request.ModelRef != nil && llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) && frozenPersonalModel.IsZero() {
		modelCtx = llmgateway.WithPersonalProviderModels(ctx)
	}
	var model ModelLock
	if request.ModelSource == PersonalChatModelSource && !isSandboxSubscription(request.ModelRef) && frozenPersonalModel.IsZero() {
		if !agentruntime.SupportsPersonalChat(request.RuntimeID) {
			return Acceptance{}, ErrInvalid
		}
		model = personalChatModel(request.ModelRef.Model)
	} else if isSandboxSubscription(request.ModelRef) {
		previous := frozenPersonalModel
		if previous.IsZero() {
			previous = lastSandboxSubscriptionLock(priorTurns, request.ModelRef.GatewayID)
		}
		model, err = a.lockSandboxSubscription(ctx, principal, request.WorkspaceID, *request.ModelRef, previous)
	} else if !frozenPersonalModel.IsZero() {
		model = frozenPersonalModel
		_, err = models.Resolve(ctx, model)
	} else if locker, ok := models.(protocolModelLocker); ok && boundModelProtocol != "" {
		model, err = locker.LockModelForProtocol(modelCtx, *request.ModelRef, request.RuntimeID, boundModelProtocol)
	} else if request.ConversationType == ConversationTypeAgentSession && request.RuntimeID == "" {
		if locker, ok := models.(modelExecutionLocker); ok {
			var execution ModelExecution
			execution, err = locker.LockModelExecution(modelCtx, request.ModelRef)
			model, request.RuntimeID = execution.Model, execution.RuntimeID
		} else {
			model, err = models.Lock(ctx)
		}
	} else if request.ModelRef == nil {
		if request.RuntimeID != "" {
			locker, ok := models.(runtimeDefaultModelLocker)
			if !ok {
				return Acceptance{}, ErrCapabilityUnavailable
			}
			model, err = locker.LockDefaultForRuntime(ctx, request.RuntimeID)
		} else {
			model, err = models.Lock(ctx)
		}
	} else if locker, ok := models.(selectedModelLocker); ok {
		model, err = locker.LockModel(modelCtx, *request.ModelRef, request.RuntimeID)
	} else {
		model, err = models.Lock(ctx)
		if err == nil && request.RuntimeID != "" && !agentruntime.Supports(request.RuntimeID, runnerv1.ModelProtocol(model.Protocol)) {
			return Acceptance{}, ErrInvalid
		}
	}
	if err != nil {
		return Acceptance{}, err
	}
	if err := validatePersonalProviderTurnModel(principal, request.ModelRef, model); err != nil {
		return Acceptance{}, err
	}
	if err := validateGroupPersonalModel(ctx, principal.SubjectID, model); err != nil {
		return Acceptance{}, err
	}
	// 原生会话仅在不支持跨协议切换的运行时上拒绝隐式迁移；多协议运行时由底层保留上下文并重启重载。
	if request.ModelSource != PersonalChatModelSource && !allowsConversationProtocolChange(request.RuntimeID, sessionModelProtocol, model.Protocol) {
		return Acceptance{}, ErrModelProtocolChangeRequiresNewConversation
	}
	if request.ConversationType == ConversationTypeAgentSession && request.RuntimeID != "" && !runtimeSupportsWorkMode(request.RuntimeID, request.WorkMode) {
		return Acceptance{}, ErrWorkModeUnsupported
	}
	if request.RetryTurnID != "" {
		if posErr := validateRetryTurnPosition(boundDetail, retrySource, retrySourceIndex); posErr != nil {
			return a.resolveRetryPositionConflict(ctx, principal, request, workModeExplicit, posErr)
		}
	}
	recallConversationID := request.ConversationID
	if recallConversationID == "" {
		recallConversationID = preparedConversationID
	}
	contextRequest := AssembleContextRequest{Principal: principal, Query: assistantMessageBody(request.Text), ProfileID: request.ProfileID}
	if recallConversationID != "" {
		contextRequest.Scope, contextRequest.ScopeID = personalmemory.ScopeConversation, recallConversationID
	}
	personalContext, err := a.turnContext(ctx, principal, request, contextRequest)
	if err != nil {
		return Acceptance{}, err
	}
	if preparedConversationID == "" && createConversation && request.wakeConversationID != "" {
		preparedConversationID = request.wakeConversationID
	}
	if preparedConversationID != "" {
		request.ConversationID = preparedConversationID
	}
	snapshot, err := a.freezeInstructions(WithMemoryQuery(ctx, request.Text), principal, request.WorkspaceID, request.ProjectID, request.ConversationID, request.ConversationType)
	if err != nil {
		return Acceptance{}, err
	}
	if request.EmployeeID != "" {
		if snapshot == nil {
			snapshot = &InstructionSnapshot{CapturedAt: time.Now().UTC()}
		}
		snapshot.Sources = append(snapshot.Sources, assignment.Source)
	}
	snapshot = appendIMOriginInstruction(ctx, snapshot, fromIM)
	if _, err = a.ResolveSelectedMCP(ctx, principal, request.WorkspaceID, StableTurnID(principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType), request.MCPSelection); err != nil {
		return Acceptance{}, err
	}
	accepted, startErr := a.turns.StartTurn(ctx, StartTurnRequest{MessageReference: messageReference, MCPSelection: request.MCPSelection, Instructions: snapshot, Thinking: request.Thinking, WorkspaceID: request.WorkspaceID, UserID: principal.SubjectID, ConversationID: request.ConversationID, ProjectRole: request.ProjectRole, ProjectID: request.ProjectID, Text: request.Text, IdempotencyKey: request.IdempotencyKey, SkillReferences: request.SkillReferences, PersonalMemorySnapshotID: personalContext.SnapshotID, PersonalMemorySnapshotSHA256: personalContext.SHA256, Model: model, DesignSession: request.DesignSession, ActionMode: actionMode, WorkMode: request.WorkMode, ConversationType: request.ConversationType, CreateConversation: createConversation && (selection.AgentBotID != "" || request.wakeConversationID != ""), RequestedConversationID: requestedConversationID, MessageID: request.wakeMessageID, AgentBotID: selection.AgentBotID, AgentBotRevision: selection.Revision, EnvironmentGeneration: environmentGeneration, SuppressMemoryCapture: request.SuppressMemoryCapture, RuntimeID: request.RuntimeID, AssistantFeature: request.AssistantFeature, QuestionResponse: request.QuestionResponse, ApprovedToolGrants: append([]agentbotv1.ApprovedToolGrant(nil), request.ApprovedToolGrants...), RetryTurnID: request.RetryTurnID})
	if startErr != nil {
		return a.retryUnavailableAsColdIntake(ctx, principal, request, startErr)
	}
	a.markFailedWakeSourceHandedOff(ctx, request)
	if a.authWaits != nil && accepted.Conversation.ID != "" && !strings.HasPrefix(request.IdempotencyKey, "connector-auth-continuation:") {
		_ = a.authWaits.CancelByConversation(ctx, principal.SubjectID, request.WorkspaceID, accepted.Conversation.ID)
	}
	if accepted.Conversation.Type == ConversationTypeAgentSession {
		a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, []Conversation{accepted.Conversation})
	}
	return accepted, nil
}
