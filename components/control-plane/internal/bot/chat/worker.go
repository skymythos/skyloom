package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

type SnapshotReader interface {
	GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error)
}

type ModelResolver interface {
	Lock(context.Context) (ModelLock, error)
	Resolve(context.Context, ModelLock) (modelconfig.FrozenModel, error)
}

type TurnToolResolver interface {
	ResolveTurnTools(context.Context, identity.Principal, string, string, string) ([]agentruntime.RuntimeTool, string, error)
}

// NewConversationToolResolver 在首轮接收前使用已校验的会话事实装配工具。
// 新会话尚未落库，不能依赖 GetConversation；工具执行仍须重查持久化状态与当前权限。
type NewConversationToolResolver interface {
	ResolveNewConversationTools(context.Context, identity.Principal, api.Conversation, string) ([]agentruntime.RuntimeTool, string, error)
}

type WorkerConfig struct {
	GroupMemories         GroupMemoryService
	SelectedMCP           SelectedMCPResolver
	InstalledCapabilities InstalledCapabilitiesResolver
	LocalConnector        LocalConnectorBridge
	// Production Agent Sessions must use the owner's development environment.
	// The explicit requirement stops a missing adapter from falling back to the shared Assistant runtime.
	AgentSessions              AgentSessionRuntime
	RequireAgentSessions       bool
	MCPPolicy                  mcpendpoint.Policy // 环境 MCP 地址的平台策略；零值只允许 HTTPS 公网地址
	ActionModes                *ActionModeService
	SessionCapabilities        AgentSessionCapabilityBridge
	RequireSessionCapabilities bool
	NativeInteractions         bool
	PlanExecution              PlanExecutionPolicy
	Repository                 Repository
	Runtime                    agentruntime.Runtime
	Principals                 PrincipalResolver
	PersonalMemory             SnapshotReader
	Models                     ModelResolver
	QueryTools                 *QueryToolRegistry
	ToolAuthorizer             QueryToolAuthorizer
	PlatformAssistant          PlatformAssistantDelegator
	SandboxDiagnostics         SandboxDiagnosticDelegator
	AssistantOperations        TurnToolResolver
	Proposals                  *ProposalService
	DesignTools                DesignToolResolver
	CollaborationTools         TurnToolResolver
	WorkflowTools              WorkflowToolResolver
	ProjectTools               ProjectToolResolver
	ThreadPublisher            ThreadMergeRequestPublisher
	Schedules                  SkybotScheduleStore
	SchedulePoller             *SkybotSchedulePoller
	KnowledgeTools             KnowledgeToolResolver
	LarkCLI                    LarkCLIResolver
	AuthorizationWaits         AuthorizationWaitStore
	ObservabilityRuns          *observabilityrun.Service
	Telemetry                  observability.Recorder
	CaptureObservationContent  bool
	WorkerID                   string
	LeaseTTL, PollInterval     time.Duration
	RuntimeBudget              agentruntime.RuntimeBudget
	RuntimeSettings            TurnTimeoutProvider
	ConsolePublicBaseURL       func(context.Context) (string, error)
	SystemPrompt               string
}

type Worker struct {
	config            WorkerConfig
	localInteractions sync.Map
	wakeup            chan struct{}
	cancel            context.CancelFunc
	done              chan struct{}
	once              sync.Once
}

func NewWorker(config WorkerConfig) (*Worker, error) {
	config.WorkerID = strings.TrimSpace(config.WorkerID)
	if config.Repository == nil || config.Runtime == nil || config.Principals == nil || config.PersonalMemory == nil || config.Models == nil || config.WorkerID == "" {
		return nil, ErrInvalid
	}
	if config.QueryTools == nil != (config.ToolAuthorizer == nil) {
		return nil, ErrInvalid
	}
	if config.LeaseTTL == 0 {
		config.LeaseTTL = 3 * time.Minute
	}
	if !validLeaseTTL(config.LeaseTTL) {
		return nil, ErrInvalid
	}
	if config.PollInterval <= 0 {
		config.PollInterval = 500 * time.Millisecond
	}
	if config.RuntimeBudget.Timeout <= 0 {
		config.RuntimeBudget.Timeout = DefaultAssistantTurnTimeout
	}
	if config.RuntimeBudget.MaxModelCalls <= 0 {
		config.RuntimeBudget.MaxModelCalls = defaultWorkerModelCalls(config)
	}
	if config.NativeInteractions && config.RuntimeBudget.MaxToolCalls == 0 {
		config.RuntimeBudget.MaxToolCalls = 16
	}
	if config.RuntimeBudget.MaxToolCalls < 0 {
		return nil, ErrInvalid
	}
	if config.PlanExecution.MaxWindows < 0 || config.PlanExecution.MaxWindows > 32 || config.PlanExecution.Timeout < 0 || config.PlanExecution.Timeout > time.Hour {
		return nil, ErrInvalid
	}
	if strings.TrimSpace(config.SystemPrompt) == "" {
		config.SystemPrompt = defaultSystemPrompt
	}
	return &Worker{config: config, wakeup: make(chan struct{}, 1), done: make(chan struct{})}, nil
}

// Trigger 唤醒 Worker 立即检查新任务并重置空闲退避。
func (w *Worker) Trigger() {
	if w != nil {
		pollbackoff.Notify(w.wakeup)
	}
}

func (w *Worker) Start(parent context.Context) {
	w.once.Do(func() {
		ctx, cancel := context.WithCancel(parent)
		w.cancel = cancel
		go safego.Run("workspace-agent-worker", func() {
			defer close(w.done)
			backoff := pollbackoff.NewIdle(w.config.PollInterval)
			for {
				processed, err := w.ProcessOne(ctx)
				if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrJobUnavailable) {
					// Durable job remains authoritative; a later poll retries or observes terminal state.
				}
				if processed {
					backoff.Reset()
					continue
				}
				if _, stopped := backoff.Wait(ctx, w.wakeup); stopped {
					return
				}
			}
		})
	})
}

func (w *Worker) Close() {
	if w.cancel == nil {
		return
	}
	w.cancel()
	<-w.done
}

func (w *Worker) ProcessOne(ctx context.Context) (bool, error) {
	lease, err := w.config.Repository.Claim(ctx, ClaimRequest{WorkerID: w.config.WorkerID, LeaseTTL: w.config.LeaseTTL})
	if errors.Is(err, ErrJobUnavailable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	running, _, err := w.config.Repository.Apply(ctx, lease, Update{Disposition: Checkpoint, Checkpoint: lease.Job.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: Event{Type: EventTurnRunning}})
	if err != nil {
		return true, err
	}
	principal, err := w.config.Principals.ResolveActivePrincipal(ctx, running.Turn.UserID)
	if err != nil || !principal.CanAccessWorkspace(running.Turn.WorkspaceID) {
		return true, w.fail(ctx, running, "principal_unavailable")
	}
	principalCtx := identity.WithPrincipal(ctx, principal)
	conversation, err := w.config.Repository.GetConversation(principalCtx, running.Turn.UserID, running.Turn.WorkspaceID, running.Turn.ConversationID)
	if err != nil {
		return true, w.fail(ctx, running, "conversation_unavailable")
	}
	snapshot, err := w.config.PersonalMemory.GetSnapshot(principalCtx, principal, running.Turn.PersonalMemorySnapshotID)
	if err != nil || snapshot.SHA256 != running.Turn.PersonalMemorySnapshotSHA256 {
		return true, w.fail(ctx, running, "personal_context_unavailable")
	}
	model, err := w.config.Models.Resolve(principalCtx, running.Turn.Model)
	if err != nil {
		return true, w.fail(ctx, running, "model_unavailable")
	}
	if !ValidConversationType(conversation.Conversation.Type) {
		return true, w.fail(ctx, running, "conversation_type_retired")
	}
	if conversation.Conversation.Type == ConversationTypeAgentSession && (w.config.AgentSessions != nil || w.config.RequireAgentSessions) {
		return true, w.runDevelopmentSession(principalCtx, running, principal, conversation, model, snapshot.Summary)
	}
	queryTools, err := w.resolveWorkerQueries(principalCtx, running.Turn, conversation.Conversation.Type)
	if err != nil {
		return true, w.fail(ctx, running, "query_tools_unavailable")
	}
	var proposalTool *AuthorizedProposalTool
	if w.config.Proposals != nil {
		proposalTool, err = NewAuthorizedProposalTool(w.config.Proposals, running.Turn.ConversationID, running.Turn.ID, running.Turn.WorkspaceID, running.Turn.UserID)
		if err != nil {
			return true, w.fail(ctx, running, "proposal_tool_unavailable")
		}
	}

	var additionalTools []agentruntime.RuntimeTool
	frozenTools, projectPrompt, err := w.baseRuntimeTools(principalCtx, principal, running.Turn, true)
	if err != nil {
		return true, w.failPreparation(ctx, running, "base_tools_failed")
	}
	var messageContent presentationContent
	presentation, presentationErr := presentationTools(messageContent.collect)
	if presentationErr != nil {
		return true, w.failPreparation(ctx, running, "ui_tools_failed")
	}
	for _, tool := range frozenTools {
		if tool.Definition().Name != "skymythos_ui_present" {
			additionalTools = append(additionalTools, tool)
		}
	}
	additionalTools = append(additionalTools, presentation...)
	var designTracker *designEventTracker
	if w.config.LarkCLI != nil {
		designTracker = &designEventTracker{repository: w.config.Repository, lease: running, authWaits: w.config.AuthorizationWaits, conversationType: ConversationTypeAssistantChat}
		principalCtx = withLarkAuthorizationReporter(principalCtx, func(ctx context.Context, required clibroker.AuthorizationRequired) error {
			return designTracker.reportLarkAuthorization(ctx, required)
		})
	}
	cliTools, cliPrompt, cliErr := w.resolveEinoMCPTools(principalCtx, principal, running.Turn)
	if cliErr != nil {
		return true, w.fail(ctx, running, "cli_tools_unavailable")
	}
	additionalTools = append(additionalTools, cliTools...)
	systemPrompt := w.config.SystemPrompt + instructionPrompt(running.Turn.Instructions) + "\n" + projectPrompt + "\n" + cliPrompt
	if running.Turn.DesignSession != nil {
		if w.config.DesignTools == nil {
			return true, w.fail(ctx, running, "design_tools_unavailable")
		}
		designRuntime, resolveErr := w.config.DesignTools.ResolveDesignSession(principalCtx, principal, running.Turn.WorkspaceID, running.Turn.ConversationID, running.Turn.ID, *running.Turn.DesignSession)
		if resolveErr != nil || strings.TrimSpace(designRuntime.SkillName) == "" || strings.TrimSpace(designRuntime.SkillVersion) == "" || len(designRuntime.Tools) == 0 {
			return true, w.fail(ctx, running, "design_tools_unavailable")
		}
		designTracker, err = newDesignEventTracker(w.config.Repository, running, designRuntime.Tools)
		if err != nil {
			return true, w.fail(ctx, running, "design_tools_unavailable")
		}
		additionalTools = append(additionalTools, designTracker.tools...)
		systemPrompt += "\n\nActive governed System Skill: " + designRuntime.SkillName + "@" + designRuntime.SkillVersion + ".\n" + strings.TrimSpace(designRuntime.SystemPrompt)
	}
	if w.config.CollaborationTools != nil && conversation.Conversation.Type == ConversationTypeAgentSession {
		collaborationTools, collaborationPrompt, resolveErr := w.config.CollaborationTools.ResolveTurnTools(principalCtx, principal, running.Turn.WorkspaceID, running.Turn.ConversationID, running.Turn.ID)
		if resolveErr != nil || len(collaborationTools) == 0 || strings.TrimSpace(collaborationPrompt) == "" {
			return true, w.fail(ctx, running, "collaboration_tools_unavailable")
		}
		additionalTools = append(additionalTools, collaborationTools...)
		systemPrompt += "\n\n" + strings.TrimSpace(collaborationPrompt)
	}
	if w.config.NativeInteractions && conversation.Conversation.Type == ConversationTypeAgentSession {
		if designTracker == nil {
			designTracker = &designEventTracker{repository: w.config.Repository, lease: running}
		}
		nativeTools, nativeErr := newNativeInteractionTools(designTracker)
		if nativeErr != nil {
			return true, w.fail(ctx, running, "native_interaction_tools_unavailable")
		}
		additionalTools = append(additionalTools, nativeTools...)
		systemPrompt += "\n\n" + nativeInteractionPrompt
	}
	assistant, err := w.fallbackAssistantCapabilities(principalCtx, conversation.Conversation.Type, running, queryTools, designTracker)
	if err != nil {
		return true, w.fail(ctx, running, "platform_assistant_unavailable")
	}
	queryTools, designTracker = assistant.queries, assistant.tracker
	additionalTools = append(additionalTools, assistant.tools...)
	systemPrompt += "\n\n" + assistant.prompt
	systemPrompt += assistantAutomationAuthoringPrompt(conversation.Conversation.Type, messageRuntimeText(w.turnMessage(conversation, running.Turn.MessageID)))
	authoringTools, authoringPrompt, failReason := w.assistantAuthoringToolsAndPrompt(conversation, running, proposalTool, designTracker)
	if failReason != "" {
		return true, w.fail(ctx, running, failReason)
	}
	additionalTools = append(additionalTools, authoringTools...)
	systemPrompt += authoringPrompt
	history, preparedTools, err := runtimeContextAndTools(conversation, running.Turn.MessageID, model.ContextWindowTokens, TurnRuntimeTools{QueryTools: queryTools, ProposalTool: proposalTool, AdditionalTools: additionalTools})
	if err != nil {
		return true, w.failPreparation(ctx, running, preparationFailureReason(err))
	}
	preparedTools = knowledgeRetrievalRuntimeTools(running.Turn, preparedTools)
	runtimeCtx, cancelRuntime := context.WithCancel(principalCtx)
	runtimeDone := make(chan struct{})
	leaseState := &runtimeLeaseState{lease: running}
	leaseWatcherDone := make(chan struct{})
	go func() {
		defer close(leaseWatcherDone)
		w.cancelRuntimeWhenLeaseEnds(runtimeCtx, cancelRuntime, leaseState, runtimeDone)
	}()
	request := agentruntime.RuntimeRequest{Protocol: model.Protocol, BaseURL: model.BaseURL, APIKey: model.APIKey, Model: model.Model, ProviderID: running.Turn.Model.ProviderID, Pricing: model.Pricing, MaxOutputTokens: model.MaxOutputTokens, TurnID: running.Turn.ID, WorkspaceID: running.Turn.WorkspaceID, SystemPrompt: systemPrompt, TrustedContext: trustedRuntimeContext(principal, running.Turn.WorkspaceID), UserMessage: messageRuntimeText(w.turnMessage(conversation, running.Turn.MessageID)), History: history, PersonalContext: snapshot.Summary, AdditionalTools: preparedTools, Budget: w.resolveTurnBudget(runtimeCtx, conversation, running.Turn)}
	observer, statisticsError := w.runtimeObserver(running, conversation, model, cancelRuntime)
	request.Observer = observer
	if conversation.Conversation.Type == ConversationTypeAssistantChat || conversation.Conversation.Type == ConversationTypeAgentSession {
		if writer, ok := w.config.Repository.(toolActivityWriter); ok {
			request.Observer = &toolActivityObserver{writer: writer, lease: running, next: request.Observer}
		}
	}
	request.CaptureObservationContent = w.config.CaptureObservationContent
	w.captureRuntimeRequest(runtimeCtx, running, conversation, model, request)
	observedRun, err := w.ensureRuntimeRun(runtimeCtx, running, conversation)
	if err != nil {
		close(runtimeDone)
		<-leaseWatcherDone
		cancelRuntime()
		return true, w.fail(ctx, leaseState.snapshot(), "observability_run_unavailable")
	}
	var result agentruntime.RuntimeResult
	if w.config.NativeInteractions && conversation.Conversation.Type == ConversationTypeAgentSession {
		designTracker.leaseTTL = w.config.LeaseTTL
		var execution *planExecution
		execution, err = newPlanExecution(designTracker, w.config.PlanExecution, request.APIKey)
		if err == nil && execution.state.Windows == 0 && !execution.state.Active {
			if entries := resumedNativePlan(conversation, running.Turn); len(entries) > 0 {
				for i := range entries {
					if entries[i].ID == "" {
						entries[i].ID = fmt.Sprintf("step-%x", sha256.Sum256([]byte(entries[i].Content)))[:29]
					}
				}
				execution.state.Entries = entries
				execution.state.Active = true
				data, _ := json.Marshal(struct {
					Entries []planEntry `json:"entries"`
				}{entries})
				err = designTracker.appendEvent(runtimeCtx, EventPlanUpdated, data)
			}
		}
		if err == nil {
			execution.refreshContext = func(ctx context.Context) (context.Context, error) {
				current, resolveErr := w.config.Principals.ResolveActivePrincipal(ctx, running.Turn.UserID)
				if resolveErr != nil || !current.CanAccessWorkspace(running.Turn.WorkspaceID) || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) {
					return ctx, ErrInvalid
				}
				return identity.WithPrincipal(ctx, current), nil
			}
			result, err = execution.run(runtimeCtx, w.config.Runtime, request)
		}
	} else {
		result, err = w.config.Runtime.Run(runtimeCtx, request)
	}
	close(runtimeDone)
	<-leaseWatcherDone
	cancelRuntime()
	postRuntimeLease := leaseState.snapshot()
	if designTracker != nil {
		postRuntimeLease = designTracker.currentLease()
		if renewed := leaseState.snapshot(); renewed.Job.LeaseUntil != nil && (postRuntimeLease.Job.LeaseUntil == nil || renewed.Job.LeaseUntil.After(*postRuntimeLease.Job.LeaseUntil)) {
			postRuntimeLease.Job.LeaseUntil = renewed.Job.LeaseUntil
		}
	}
	if statsErr := statisticsError(); statsErr != nil {
		return true, w.failRuntime(ctx, postRuntimeLease, statsErr, result.Presentation)
	}
	content := messageContent.complete(strings.TrimSpace(result.Text))
	if err != nil || len(content) == 0 {
		persistErr := w.persistRuntimeRun(ctx, observedRun, "failed")
		return true, errors.Join(w.failRuntime(ctx, postRuntimeLease, err, result.Presentation), persistErr)
	}
	messageID, err := newID("chat-message-")
	if err != nil {
		return true, w.fail(ctx, postRuntimeLease, "message_id_failed")
	}
	var contextUsage *ContextUsage
	if result.LastInputTokens > 0 {
		contextUsage = &ContextUsage{UsedTokens: result.LastInputTokens, CapacityTokens: model.ContextWindowTokens}
	}
	message := &Message{ID: messageID, ConversationID: running.Turn.ConversationID, TurnID: running.Turn.ID, Role: "assistant", Text: chatcontent.Text(content), Content: content, ContentRevision: 1, CreatedAt: time.Now().UTC()}
	data, _ := json.Marshal(struct {
		Message      *Message                         `json:"message"`
		UIArtifacts  []UIArtifact                     `json:"uiArtifacts,omitempty"`
		Presentation agentruntime.RuntimePresentation `json:"presentation,omitempty"`
		Status       string                           `json:"status"`
		Usage        agentruntime.Usage               `json:"usage"`
		ContextUsage *ContextUsage                    `json:"contextUsage,omitempty"`
	}{Message: message, UIArtifacts: chatcontent.Artifacts(content), Status: "succeeded", Usage: result.Usage, ContextUsage: contextUsage, Presentation: result.Presentation})
	finalLease := postRuntimeLease
	_, _, err = w.config.Repository.Apply(ctx, finalLease, Update{
		Disposition: Complete, Checkpoint: finalLease.Job.Checkpoint, ExpectedRevision: finalLease.Turn.Revision,
		Event:            Event{Type: EventTurnSucceeded, Data: data},
		AssistantMessage: message,
	})
	if err != nil {
		return true, err
	}
	return true, w.persistRuntimeRun(ctx, observedRun, "completed")
}

func (w *Worker) resolveTurnBudget(ctx context.Context, conversation ConversationDetail, turn Turn) agentruntime.RuntimeBudget {
	budget := w.config.RuntimeBudget
	if w.config.RuntimeSettings != nil {
		if timeout, err := w.config.RuntimeSettings.EffectiveTurnTimeout(ctx); err == nil && timeout > 0 {
			budget.Timeout = timeout
		}
	}
	return authoringRuntimeBudget(budget, conversation, turn)
}

func (w *Worker) cancelRuntimeWhenLeaseEnds(ctx context.Context, cancel context.CancelFunc, state *runtimeLeaseState, done <-chan struct{}) {
	checkTicker := time.NewTicker(250 * time.Millisecond)
	defer checkTicker.Stop()
	renewTicker := time.NewTicker(max(min(w.config.LeaseTTL/3, 30*time.Second), 250*time.Millisecond))
	defer renewTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-renewTicker.C:
			if !renewRuntimeLeaseWithRepo(ctx, w.config.Repository, w.config.LeaseTTL, state) {
				cancel()
				return
			}
		case <-checkTicker.C:
			if active, err := w.config.Repository.LeaseActive(ctx, state.snapshot()); err != nil || !active {
				cancel()
				return
			}
		}
	}
}

func (w *Worker) turnMessage(detail ConversationDetail, messageID string) Message {
	for _, message := range detail.Messages {
		if message.ID == messageID {
			return message
		}
	}
	return Message{}
}

const unknownModelHistoryCharacters = 64 << 10

func boundedRuntimeHistory(messages []Message, contextWindowTokens int) []agentruntime.RuntimeMessage {
	limit := unknownModelHistoryCharacters
	if contextWindowTokens > 0 {
		if contextWindowTokens > (512<<10)/3 {
			limit = 512 << 10
		} else {
			limit = contextWindowTokens * 3
		}
	}
	result := make([]agentruntime.RuntimeMessage, 0, len(messages))
	characters := 0
	omitted := false
	for index := len(messages) - 1; index >= 0; index-- {
		text := messageRuntimeText(messages[index])
		// 纯 UI 正文没有可重放的文字，不能向只接受文字的模型接口发送空消息。
		if text == "" {
			continue
		}
		if characters+len(text) > limit {
			omitted = true
			break
		}
		characters += len(text)
		result = append(result, agentruntime.RuntimeMessage{Role: messages[index].Role, Text: text})
	}
	for left, right := 0, len(result)-1; left < right; left, right = left+1, right-1 {
		result[left], result[right] = result[right], result[left]
	}
	if omitted {
		result = append([]agentruntime.RuntimeMessage{{Role: "user", Text: "[Earlier conversation messages were omitted to keep model context bounded.]"}}, result...)
	}
	return result
}

func (w *Worker) fail(ctx context.Context, lease Lease, code string, presentation ...agentruntime.RuntimePresentation) error {
	return w.failWithMessage(ctx, lease, code, "Workspace Agent turn failed", presentation...)
}

// failRuntime stores a user-safe explanation on the durable Turn. Runtime
// adapters supply fixed safe diagnostics at the failing boundary. Never replace
// those with a generic error (in particular, a tool timeout is not a model timeout).
func (w *Worker) failRuntime(ctx context.Context, lease Lease, cause error, presentation agentruntime.RuntimePresentation) error {
	message := "当前记录未包含具体失败原因，请根据本轮标识排查。"
	switch {
	case strings.TrimSpace(presentation.FailureMessage) != "":
		message = presentation.FailureMessage
	case errors.Is(cause, context.DeadlineExceeded):
		message = "本轮执行超时，当前记录未标明超时环节，请根据本轮标识排查。"
	case errors.Is(cause, context.Canceled):
		message = "本轮运行已取消或执行租约已失效，请重试。"
	case cause == nil:
		message = "模型未返回可用回复，请检查响应内容与协议兼容性。"
		presentation.FailureStage = "model_response"
		presentation.FailureReason = "empty_response"
	case presentation.FailureReason == "authentication_failed":
		message = "模型网关认证失败，请检查平台模型凭据。"
	case presentation.FailureReason == "access_denied":
		message = "模型网关拒绝访问，请检查平台模型权限。"
	case presentation.FailureReason == "rate_limited":
		message = "模型服务限流，请稍后重试。"
	case presentation.FailureReason == "upstream_unavailable":
		message = "模型服务暂时不可用，请稍后重试。"
	case presentation.FailureReason == "timeout":
		message = "模型响应超时，请稍后重试。"
	case presentation.FailureReason == "model_budget_exhausted":
		message = "模型调用次数已达到本轮上限，请简化问题或分步提问后重试。"
	case presentation.FailureReason == "tool_budget_exhausted":
		message = "工具调用次数已达到本轮上限，请缩小操作范围或分步执行后重试。"
	case presentation.FailureReason == "provider_rejected":
		message = "模型服务拒绝了本次请求，请检查模型配置后重试。"
	}
	return w.failWithMessage(ctx, lease, "runtime_failed", message, presentation)
}

func (w *Worker) failWithMessage(ctx context.Context, lease Lease, code, message string, presentation ...agentruntime.RuntimePresentation) error {
	payload := map[string]any{"status": "failed", "code": code}
	if len(presentation) > 0 {
		payload["presentation"] = presentation[0]
	}
	data, _ := json.Marshal(payload)
	_, _, err := w.config.Repository.Apply(ctx, lease, Update{Disposition: Fail, Checkpoint: lease.Job.Checkpoint, ExpectedRevision: lease.Turn.Revision, FailureCode: code, FailureMessage: message, Event: Event{Type: EventTurnFailed, Data: data}})
	if err != nil {
		return fmt.Errorf("fail Workspace Agent turn: %w", err)
	}
	return nil
}

func principalAuthorizationFingerprint(principal identity.Principal) [32]byte {
	parts := []string{principal.SubjectID, string(principal.Status), string(principal.PlatformRole)}
	for _, role := range principal.Roles {
		parts = append(parts, "role:"+string(role))
	}
	for _, id := range principal.WorkspaceIDs {
		parts = append(parts, "workspace:"+id)
	}
	for _, membership := range principal.Memberships {
		parts = append(parts, "membership:"+membership.WorkspaceID+":"+string(membership.Role))
	}
	for _, membership := range principal.OrganizationMemberships {
		parts = append(parts, "organization:"+membership.OrganizationID+":"+string(membership.Role))
	}
	sort.Strings(parts)
	data, _ := json.Marshal(parts)
	return sha256.Sum256(data)
}

func (w *Worker) assistantAuthoringToolsAndPrompt(
	conversation ConversationDetail,
	running Lease,
	proposalTool *AuthorizedProposalTool,
	tracker *designEventTracker,
) ([]agentruntime.RuntimeTool, string, string) {
	if conversation.Conversation.Type != ConversationTypeAssistantChat || hasGroupInstruction(running.Turn.Instructions) {
		return nil, "", ""
	}
	resourceKind, authoringActive := conversationResourceAuthoring(conversation, running.Turn.MessageID)
	if !authoringActive {
		return nil, "", ""
	}
	if tracker == nil {
		tracker = &designEventTracker{repository: w.config.Repository, lease: running}
	}
	questionTools, qErr := newAssistantQuestionTool(tracker)
	if qErr != nil {
		return nil, "", "native_interaction_tools_unavailable"
	}
	tools := append([]agentruntime.RuntimeTool{}, questionTools...)
	if proposalTool != nil {
		resourceTools, rErr := resourceProposalRuntimeTool(proposalTool)
		if rErr != nil {
			return nil, "", "proposal_tool_unavailable"
		}
		tools = append(tools, resourceTools...)
	}
	return tools, "\n\n" + assistantResourceAuthoringPrompt(resourceKind), ""
}
