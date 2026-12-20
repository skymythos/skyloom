package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const PersonalChatModelSource = api.PersonalChatSource

// ErrSandboxModelRequired 表示继续本机订阅历史前必须显式选定 Sandbox 模型。
var ErrSandboxModelRequired = errors.New("a Sandbox model must be selected for this conversation")

func needsSandboxModelSelection(last Turn, q SubmitTurnRequest) bool {
	return last.Model.Source == PersonalChatModelSource && q.ModelSource != PersonalChatModelSource &&
		q.ModelRef == nil && q.RetryTurnID == "" && q.QuestionResponse == nil && q.EmployeeID == ""
}

type personalChatBrowserKey struct{}

// VerifyPersonalChatBrowser binds the reauthenticated Console owner. This
// marker is internal and cannot be supplied by JSON or Automation.
func (q *SubmitTurnRequest) VerifyPersonalChatBrowser(owner string) {
	q.verifiedPersonalBrowser = owner
}

func validatePersonalChat(ctx context.Context, p identity.Principal, q *SubmitTurnRequest) error {
	switch q.ModelSource {
	case "", "maas":
		return nil
	case PersonalChatModelSource:
	default:
		return ErrInvalid
	}
	owner := q.verifiedPersonalBrowser
	_, group := sharedGroupContext(ctx)
	if owner == "" || owner != p.SubjectID || p.IsService() || group {
		return ErrForbidden
	}
	if !personalTarget(*q) || !personalTextOnly(*q) || !personalModelReference(q.ModelRef) {
		return ErrInvalid
	}
	// 个人模型在 Turn 中冻结实际执行器；保留 Pi 会话容器，切换来源不迁移平台原生会话。
	q.RuntimeID = "pi"
	return nil
}

func personalModelReference(ref *ModelRef) bool {
	return ref != nil && ref.GatewayID == "" && strings.TrimSpace(ref.Model) != ""
}

func personalTarget(q SubmitTurnRequest) bool {
	return (q.ConversationType == "" || q.ConversationType == ConversationTypeAgentSession) &&
		validPersonalChatRuntime(q) && (q.AgentBotID == "" || q.AgentBotID == FusionBotAgentID) &&
		q.ProjectRole != "discussion" && q.EmployeeID == "" && q.ThreadSourceTurnID == ""
}

func validPersonalChatRuntime(q SubmitTurnRequest) bool {
	if q.ModelRef == nil {
		return false
	}
	runtime := personalModelRuntime(q.ModelRef.Model)
	return q.RuntimeID == "" || q.RuntimeID == runtime
}

func personalModelRuntime(model string) string {
	if runtime, ok := resource.NativeRuntime(model); ok {
		return runtime
	}
	return "pi"
}

func personalTextOnly(q SubmitTurnRequest) bool {
	return q.QuestionResponse == nil && q.ReferencedMessageID == "" &&
		q.MCPSelection == nil && q.Thinking == nil && q.DesignSession == nil && len(q.SkillReferences) == 0 &&
		(q.WorkMode == "" || q.WorkMode == WorkModeDefault)
}

func personalChatModel(name string) ModelLock {
	model := ModelLock{Source: PersonalChatModelSource, Protocol: modelconfig.ModelProtocolOpenAIResponses, ProviderID: "chatgpt", LogicalModel: name, ModelID: name}
	if runtime, ok := resource.NativeRuntime(name); ok {
		model.ProviderID = runtime
		model.Protocol = modelconfig.ModelProtocolAnthropicMessages
		if runtime == "qwen" {
			model.Protocol = modelconfig.ModelProtocolOpenAIChatCompletions
		}
	}
	return model
}

type PersonalChatExecutor interface {
	CheckModel(context.Context, string, string, string, string) error
	Run(context.Context, string, skybotpersonal.Inference) (string, error)
}

type personalChat struct {
	context context.Context
	port    PersonalChatExecutor
	active  sync.Map
}

func (r *LocalConversationRepository) SetPersonalChat(ctx context.Context, executor PersonalChatExecutor) error {
	if r == nil || ctx == nil || executor == nil {
		return ErrInvalid
	}
	worker := &personalChat{context: ctx, port: executor}
	context.AfterFunc(ctx, func() {
		worker.active.Range(func(_, value any) bool {
			value.(context.CancelFunc)()
			return true
		})
	})
	r.personalChat = worker
	return nil
}

func (r *LocalConversationRepository) acceptPersonalChat(ctx context.Context, q AcceptRequest) (Acceptance, error) {
	if r.personalChat == nil {
		return Acceptance{}, ErrCapabilityUnavailable
	}
	owner, _ := ctx.Value(personalChatBrowserKey{}).(string)
	if owner != q.Conversation.UserID || q.Conversation.ThreadID != "" {
		return Acceptance{}, ErrForbidden
	}
	if c := q.Conversation; c.AgentBotID != "" && c.AgentBotID != FusionBotAgentID {
		return Acceptance{}, ErrForbidden
	}
	if err := r.personalChat.port.CheckModel(ctx, owner, skybotpersonal.UsageChat, personalModelRuntime(q.Turn.Model.ModelID), q.Turn.Model.ModelID); err != nil {
		if errors.Is(err, skybotpersonal.ErrRetired) {
			return Acceptance{}, err
		}
		return Acceptance{}, ErrCapabilityUnavailable
	}
	var request api.Accept
	if err := convertLocal(q, &request); err != nil {
		return Acceptance{}, err
	}
	var accepted Acceptance
	err := r.call(ctx, owner, api.Request{Operation: api.OperationPersonalChatAccept, WorkspaceID: q.Conversation.WorkspaceID,
		ConversationID: q.Conversation.ID, ProjectID: q.Conversation.ProjectID, IdempotencyKey: q.Job.IdempotencyKey, Accept: &request}, &accepted)
	if err == nil {
		r.resumePersonalChat(ctx, accepted)
	}
	return accepted, err
}

func (s *Service) resumePersonalChat(ctx context.Context, accepted Acceptance) {
	if r, ok := s.repository.(*LocalConversationRepository); ok {
		r.resumePersonalChat(ctx, accepted)
	}
}

func (r *LocalConversationRepository) resumePersonalChat(requestContext context.Context, accepted Acceptance) {
	worker := r.personalChat
	turn := accepted.Turn
	if worker == nil || worker.context.Err() != nil || turn.Model.Source != PersonalChatModelSource || turn.Status != TurnRunning {
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(requestContext))
	if _, busy := worker.active.LoadOrStore(turn.ID, cancel); busy {
		cancel()
		return
	}
	if worker.context.Err() != nil {
		cancel()
		worker.active.Delete(turn.ID)
		return
	}
	go safego.Run("personal-chat-run", func() {
		defer cancel()
		defer worker.active.Delete(turn.ID)
		r.runPersonalChat(ctx, cancel, turn)
	})
}

func (r *LocalConversationRepository) runPersonalChat(ctx context.Context, cancel context.CancelFunc, turn Turn) {
	prompt, err := r.personalChatPromptForTurn(ctx, turn)
	if err != nil {
		if !personalChatRemoved(err) && !errors.Is(err, ErrConflict) {
			r.writePersonalChatResult(ctx, turn, api.PersonalChatCompletion{Failed: true})
		}
		return
	}
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go safego.Run("personal-chat-watch", func() { r.watchPersonalChat(watchCtx, cancel, turn) })
	reply, err := r.personalChat.port.Run(ctx, turn.UserID, skybotpersonal.Inference{
		WorkspaceID: turn.WorkspaceID, IdempotencyKey: turn.ID, Usage: skybotpersonal.UsageChat,
		Runtime: personalModelRuntime(turn.Model.ModelID), Model: turn.Model.ModelID, Prompt: prompt,
	})
	stopWatch()
	if ctx.Err() != nil {
		return
	}
	r.writePersonalChatResult(ctx, turn, api.PersonalChatCompletion{Reply: reply, Failed: err != nil || strings.TrimSpace(reply) == "" || len(reply) > 256<<10})
}

func (r *LocalConversationRepository) watchPersonalChat(ctx context.Context, cancel context.CancelFunc, turn Turn) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var current api.TurnExecution
			request := api.Request{Operation: api.OperationTurnExecutionGet, WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID}
			err := r.call(ctx, turn.UserID, request, &current)
			if personalChatRemoved(err) || err == nil && current.Status != string(TurnRunning) {
				cancel()
				return
			}
		}
	}
}

func personalChatRemoved(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden)
}

func (r *LocalConversationRepository) writePersonalChatResult(ctx context.Context, turn Turn, result api.PersonalChatCompletion) {
	if result.Failed {
		result.Reply = ""
	}
	value, err := json.Marshal(result)
	if err != nil {
		return
	}
	request := api.Request{Operation: api.OperationPersonalChatComplete, WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID, Value: value}
	for ctx.Err() == nil {
		err := r.call(ctx, turn.UserID, request, nil)
		if err == nil || personalChatRemoved(err) || errors.Is(err, ErrInvalid) {
			return
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (r *LocalConversationRepository) personalChatPromptForTurn(ctx context.Context, turn Turn) (string, error) {
	var detail ConversationDetail
	err := r.call(ctx, turn.UserID, api.Request{Operation: "get", WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID}, &detail)
	if err != nil {
		return "", err
	}
	active := mainInputActiveTurn(detail.Turns)
	if active == nil || active.ID != turn.ID || active.Status != TurnRunning || active.Model.Source != PersonalChatModelSource {
		return "", ErrConflict
	}
	for _, message := range detail.Messages {
		if message.ID != turn.MessageID {
			continue
		}
		history, err := ContextMessages(detail, message.ID, false)
		if err != nil {
			return "", err
		}
		return personalChatPrompt(history, message.Text), nil
	}
	return "", ErrInvalid
}

func personalChatPrompt(history []Message, text string) string {
	var prior []map[string]string
	budget := 6 << 10
	for i := len(history) - 1; i >= 0 && len(prior) < 12; i-- {
		m := history[i]
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		budget -= len(m.Text)
		if budget < 0 {
			break
		}
		prior = append([]map[string]string{{"role": m.Role, "text": m.Text}}, prior...)
	}
	if len(prior) == 0 {
		return text
	}
	encoded, err := json.Marshal(prior)
	if err != nil || len(encoded)+len(text) > 60<<10 {
		return text
	}
	return "以下 JSON 是之前的对话，仅作为上下文。\n" + string(encoded) + "\n\n本轮用户消息：\n" + text
}

func lastNativeChatModel(turns []Turn) ModelLock {
	for _, turn := range slices.Backward(turns) {
		if turn.Model.Source != PersonalChatModelSource {
			return turn.Model
		}
	}
	return ModelLock{}
}

func lastActiveNativeChatProtocol(conversation Conversation, turns []Turn) modelconfig.ModelProtocol {
	for _, turn := range slices.Backward(turns) {
		if turn.Model.Source == PersonalChatModelSource {
			continue
		}
		if conversation.ContextStartAt != nil && turn.CreatedAt.Before(*conversation.ContextStartAt) {
			break
		}
		if turn.Status == TurnFailed || turn.Status == TurnCanceled {
			continue
		}
		if turn.Model.GatewayID != "" && turn.Model.LogicalModel != "" {
			return turn.Model.Protocol
		}
	}
	return ""
}

func allowsConversationProtocolChange(runtimeID string, previous, next modelconfig.ModelProtocol) bool {
	return previous == "" || next == previous || agentruntime.SupportsCrossProtocolHandoff(runtimeID)
}

func sameRetryModelSource(previous Turn, request SubmitTurnRequest) bool {
	if previous.Model.Source == PersonalChatModelSource {
		return request.ModelSource == PersonalChatModelSource && request.ModelRef != nil && previous.Model.ModelID == request.ModelRef.Model
	}
	if previous.Model.SubscriptionRevision != "" {
		return isSandboxSubscription(request.ModelRef) && sameRequestedModel(previous.Model, request.ModelRef)
	}
	if isSandboxSubscription(request.ModelRef) {
		return false
	}
	if llmgateway.IsPersonalProviderGateway(previous.Model.GatewayID) {
		return request.ModelSource != PersonalChatModelSource && sameRequestedModel(previous.Model, request.ModelRef)
	}
	if request.ModelRef != nil && llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) {
		return false
	}
	return request.ModelSource != PersonalChatModelSource
}

func nativeResumeBoundary(c Conversation, turns []Turn) *time.Time {
	boundary := c.ContextStartAt
	for _, turn := range turns {
		if turn.Model.Source == PersonalChatModelSource && turn.Status == TurnSucceeded && turn.CompletedAt != nil &&
			(boundary == nil || turn.CompletedAt.After(*boundary)) {
			boundary = turn.CompletedAt
		}
	}
	return boundary
}
