package application

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type learningConversationReader interface {
	GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error)
}

// learningConversationHistory 读取来源事实，不触发依赖同一来源的记忆召回。
type learningConversationHistory struct{ chat *workspaceagent.Application }

func (h learningConversationHistory) GetConversation(ctx context.Context, p iam.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	return h.chat.GetConversationEvidence(ctx, p, ws, id)
}

type learningScopeAuthorizer struct {
	chat  learningConversationReader
	tasks taskcontract.TaskService
}

func (a learningScopeAuthorizer) AuthorizeLearningScope(ctx context.Context, p iam.Principal, ws string, scope personalmemory.Scope, id string) error {
	if p.Status != iam.UserActive || !p.CanAccessWorkspace(ws) {
		return personalmemory.ErrForbidden
	}
	switch scope {
	case personalmemory.ScopeConversation:
		value, err := a.chat.GetConversation(ctx, p, ws, id)
		if err != nil {
			return personalmemory.ErrForbidden
		}
		if value.Conversation.Type != workspaceagent.ConversationTypeAgentSession && value.Conversation.Type != workspaceagent.ConversationTypeAssistantChat {
			return personalmemory.ErrForbidden
		}
		return nil
	case personalmemory.ScopeTask:
		value, err := a.tasks.Snapshot(ctx, ws, id)
		if err != nil || value.CreatedByUserID != p.SubjectID {
			return personalmemory.ErrForbidden
		}
		return nil
	default:
		return personalmemory.ErrInvalid
	}
}

type localLearningSource interface {
	PendingLearning(context.Context, string) ([]api.LearningSource, error)
	CompleteLearning(context.Context, string, api.LearningSource) error
	LearningText(context.Context, string, api.LearningSource) (string, error)
}
type hostedLearningSource interface {
	ClaimHostedLearning(context.Context, int, time.Duration) ([]workspaceagent.HostedLearningReference, error)
	CompleteHostedLearning(context.Context, workspaceagent.HostedLearningReference) error
	RetryHostedLearning(context.Context, workspaceagent.HostedLearningReference, time.Duration) error
}
type conversationLearning struct {
	memorySince      time.Time
	diagnostics      *diagnosticLearningRuntime
	runtimeDisabled  bool
	employees        *employee.Service
	employeeLearning *employeelearning.Service
	local            localLearningSource
	hosted           hostedLearningSource
	chat             learningConversationReader
	principals       collaborationPrincipals
	memory           personalmemory.Service
}

// reconcileHosted consumes references saved in the same transaction as a
// terminal Assistant turn. Every attempt rereads owner, scope, and Turn state
// before accessing conversation text; CAS leases make crashes retryable.
func (l conversationLearning) reconcileHosted(ctx context.Context) error {
	if l.runtimeDisabled {
		return nil
	}
	if l.hosted == nil || l.employeeLearning == nil || l.employees == nil {
		return nil
	}
	refs, err := l.hosted.ClaimHostedLearning(ctx, 1, 5*time.Minute)
	if err != nil {
		return err
	}
	var joined error
	for _, ref := range refs {
		if ctx.Err() != nil {
			return errors.Join(joined, ctx.Err())
		}
		workCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		processErr := l.captureHostedReference(workCtx, ref)
		cancel()
		settleCtx, settleCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if processErr == nil || errors.Is(processErr, personalmemory.ErrForbidden) || errors.Is(processErr, workspaceagent.ErrNotFound) {
			joined = errors.Join(joined, l.hosted.CompleteHostedLearning(settleCtx, ref))
			settleCancel()
			continue
		}
		delay := time.Duration(1<<min(ref.Attempts, 6)) * 5 * time.Second
		joined = errors.Join(joined, processErr, l.hosted.RetryHostedLearning(settleCtx, ref, delay))
		settleCancel()
	}
	return joined
}

func (l conversationLearning) captureHostedReference(ctx context.Context, ref workspaceagent.HostedLearningReference) error {
	principal, err := l.principals.ResolveActivePrincipal(ctx, ref.UserID)
	if err != nil || principal.SubjectID != ref.UserID || principal.Status != iam.UserActive || principal.IsService() || !principal.CanAccessWorkspace(ref.WorkspaceID) {
		return personalmemory.ErrForbidden
	}
	detail, err := l.chat.GetConversation(ctx, principal, ref.WorkspaceID, ref.ConversationID)
	if err != nil {
		return err
	}
	if detail.Conversation.ID != ref.ConversationID || detail.Conversation.UserID != ref.UserID || detail.Conversation.WorkspaceID != ref.WorkspaceID || detail.Conversation.Type != workspaceagent.ConversationTypeAssistantChat {
		return personalmemory.ErrForbidden
	}
	if !l.memorySince.IsZero() && olderMemorySource(detail, ref.TurnID, l.memorySince) {
		return nil
	}
	terminal := false
	for _, turn := range detail.Turns {
		if turn.ID == ref.TurnID {
			terminal = turn.Status == workspaceagent.TurnSucceeded || turn.Status == workspaceagent.TurnFailed || turn.Status == workspaceagent.TurnCanceled
			break
		}
	}
	if !terminal {
		return employee.ErrNotReady
	}
	if conversationHasUnconfirmedQuestions(detail, ref.TurnID) {
		return nil
	}
	if l.diagnostics != nil {
		if err := l.diagnostics.reconcileConversation(ctx, principal, ref.WorkspaceID, ref.ConversationID); err != nil {
			return err
		}
	}
	emp, err := l.learningEmployee(ctx, principal, detail, ref.TurnID)
	if err != nil {
		return err
	}
	source := employeelearning.Source{WorkspaceID: ref.WorkspaceID, ProjectID: detail.Conversation.ProjectID, ConversationID: ref.ConversationID, TurnID: ref.TurnID}
	evidence, err := l.employeeLearning.Capture(ctx, principal, emp.EmployeeID, source)
	if err != nil {
		return err
	}
	if _, err = l.employeeLearning.ReconcileAdoptions(ctx, principal, emp.EmployeeID, source); err != nil {
		return err
	}
	return l.employeeLearning.Distill(ctx, principal, emp.EmployeeID, evidence)
}

// LoadEvidence 每次提炼（包括重试）重新检查当前来源权限，撤权或删除后不再读取正文。
func (l conversationLearning) LoadEvidence(ctx context.Context, e personalmemory.MemoryEvidence) (string, error) {
	principal, err := l.principals.ResolveActivePrincipal(ctx, e.UserID)
	if err != nil || principal.SubjectID != e.UserID || principal.Status != iam.UserActive || principal.IsService() || !principal.CanAccessWorkspace(e.WorkspaceID) {
		return "", personalmemory.ErrForbidden
	}
	detail, err := l.chat.GetConversation(ctx, principal, e.WorkspaceID, e.ScopeID)
	if err != nil {
		return "", err
	}
	if detail.Conversation.UserID != e.UserID || detail.Conversation.ID != e.ScopeID || detail.Conversation.WorkspaceID != e.WorkspaceID || detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession || detail.Conversation.ProjectID != e.ProjectID || e.Source.Kind != "conversation_ref" || e.Source.URI != "conversation:"+e.ScopeID+"/turn:"+e.Source.Label {
		return "", personalmemory.ErrForbidden
	}
	if !l.memorySince.IsZero() && olderMemorySource(detail, e.Source.Label, l.memorySince) {
		return "", personalmemory.ErrForbidden
	}
	if detail.Conversation.Type == workspaceagent.ConversationTypeAssistantChat {
		var text strings.Builder
		for _, message := range detail.Messages {
			if message.TurnID == e.Source.Label && message.Role == "user" {
				text.WriteString(message.Text)
				text.WriteString("\n")
			}
		}
		return text.String(), nil
	}
	if detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
		return "", personalmemory.ErrForbidden
	}
	return l.local.LearningText(ctx, e.UserID, api.LearningSource{WorkspaceID: e.WorkspaceID, ConversationID: e.ScopeID, TurnID: e.Source.Label, ProjectID: e.ProjectID})
}

func (l conversationLearning) reconcile(ctx context.Context, user string) error {
	if l.runtimeDisabled {
		return nil
	}
	ctx = executionenvironment.WithMachine(ctx, "")
	sources, err := l.local.PendingLearning(ctx, user)
	if err != nil {
		return err
	}
	return l.reconcileSources(ctx, user, sources)
}

func (l conversationLearning) reconcileSources(ctx context.Context, user string, sources []api.LearningSource) error {
	if l.runtimeDisabled {
		return nil
	}
	principal, err := l.principals.ResolveActivePrincipal(ctx, user)
	if err != nil || principal.SubjectID != user || principal.Status != iam.UserActive || principal.IsService() {
		return personalmemory.ErrForbidden
	}
	var joined error
	for _, source := range sources {
		if !principal.CanAccessWorkspace(source.WorkspaceID) {
			continue
		}
		detail, readErr := l.chat.GetConversation(ctx, principal, source.WorkspaceID, source.ConversationID)
		if errors.Is(readErr, workspaceagent.ErrForbidden) || errors.Is(readErr, workspaceagent.ErrNotFound) {
			joined = errors.Join(joined, l.local.CompleteLearning(ctx, user, source))
			continue
		}
		if readErr != nil {
			joined = errors.Join(joined, readErr)
			continue
		}
		if !l.memorySince.IsZero() && olderMemorySource(detail, source.TurnID, l.memorySince) {
			joined = errors.Join(joined, l.local.CompleteLearning(ctx, user, source))
			continue
		}
		if detail.Conversation.UserID != user || detail.Conversation.WorkspaceID != source.WorkspaceID || detail.Conversation.ID != source.ConversationID {
			joined = errors.Join(joined, personalmemory.ErrForbidden)
			continue
		}
		if detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession || detail.Conversation.ProjectID != source.ProjectID {
			joined = errors.Join(joined, l.local.CompleteLearning(ctx, user, source))
			continue
		}
		if conversationHasUnconfirmedQuestions(detail, source.TurnID) {
			joined = errors.Join(joined, l.local.CompleteLearning(ctx, user, source))
			continue
		}
		// 正式员工链路不再把执行方法写入“关于我”；兼容测试/旧装配保留原端口。
		var captureErr error
		if l.employees != nil && l.employeeLearning != nil {
			emp, identityErr := l.learningEmployee(ctx, principal, detail, source.TurnID)
			captureErr = identityErr
			if identityErr == nil {
				ref := employeelearning.Source{WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, ConversationID: source.ConversationID, TurnID: source.TurnID}
				for _, turn := range detail.Turns {
					if turn.ID == source.TurnID && turn.Instructions != nil {
						for _, entry := range turn.Instructions.Sources {
							if entry.Kind == "group_context_binding" && entry.Enabled {
								ref.AudienceKind = "group"
								ref.AudienceID = entry.ID
							}
						}
					}
				}
				e, capture := l.employeeLearning.Capture(ctx, principal, emp.EmployeeID, ref)
				captureErr = capture
				if capture == nil {
					// 先核对执行时冻结的方法版本，再提炼本轮，避免本轮先改写版本或变成自我验证来源。
					_, captureErr = l.employeeLearning.ReconcileAdoptions(ctx, principal, emp.EmployeeID, ref)
					if captureErr == nil {
						captureErr = l.employeeLearning.Distill(ctx, principal, emp.EmployeeID, e)
					}
				}
			}
		} else {
			_, captureErr = l.memory.CaptureEvidence(ctx, principal, personalmemory.CaptureEvidenceRequest{WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, IdempotencyKey: "local-conversation-turn:" + source.TurnID, Scope: personalmemory.ScopeConversation, ScopeID: source.ConversationID, Title: "会话经验整理", Source: personalmemory.Source{Kind: "conversation_ref", Label: source.TurnID, URI: "conversation:" + source.ConversationID + "/turn:" + source.TurnID}})
		}
		if captureErr != nil {
			joined = errors.Join(joined, captureErr)
			continue
		}
		joined = errors.Join(joined, l.local.CompleteLearning(ctx, user, source))
	}
	return joined
}

// 身份取自本轮冻结来源，不能把专业员工贡献统统归到Root，也不以显示名猜身份。
func (l conversationLearning) learningEmployee(ctx context.Context, p iam.Principal, detail workspaceagent.ConversationDetail, turnID string) (employee.Instance, error) {
	var target *workspaceagent.Turn
	for i := range detail.Turns {
		if detail.Turns[i].ID == turnID {
			target = &detail.Turns[i]
			break
		}
	}
	if target == nil {
		return employee.Instance{}, employee.ErrNotFound
	}
	id := ""
	if target.Instructions != nil {
		for _, entry := range target.Instructions.Sources {
			if entry.Kind == "employee_identity" && entry.Enabled {
				if id != "" && id != entry.ID {
					return employee.Instance{}, employee.ErrForbidden
				}
				id = entry.ID
			}
		}
	}
	if id == "" {
		if detail.Conversation.AgentBotID != "" && detail.Conversation.AgentBotID != workspaceagent.FusionBotAgentID {
			return employee.Instance{}, employee.ErrForbidden
		}
		return l.employees.EnsureRoot(ctx, p)
	}
	v, err := l.employees.Get(ctx, p, id, employee.ExecutionScope{WorkspaceID: detail.Conversation.WorkspaceID, ProjectID: detail.Conversation.ProjectID})
	if err != nil {
		return employee.Instance{}, err
	}
	return v.Instance, nil
}

const (
	learningPollBase = 5 * time.Second
	learningPollMax  = 60 * time.Second
)

func nextLearningPollDelay(base, limit time.Duration, consecutiveFailures int) time.Duration {
	if base <= 0 {
		return 0
	}
	if limit <= 0 || limit < base {
		limit = base
	}
	if consecutiveFailures <= 0 {
		return base
	}
	shift := min(consecutiveFailures, 4)
	delay := base << shift
	if delay <= 0 || delay > limit {
		return limit
	}
	return delay
}

func waitLearningPollDelay(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func runLearningLoop(ctx context.Context, base, limit time.Duration, step func(context.Context) (string, error)) {
	lastFailure := ""
	failures := 0
	for {
		stage, err := step(ctx)
		if ctx.Err() != nil {
			return
		}
		lastFailure = observeConversationLearning(slog.Default(), lastFailure, stage, err)
		if err != nil {
			failures++
		} else {
			failures = 0
		}
		if !waitLearningPollDelay(ctx, nextLearningPollDelay(base, limit, failures)) {
			return
		}
	}
}

// runConversationLearning 仅在现有运行环境中拉取引用，不启动机器、不延长租期；无正文进入 PG outbox。
func runConversationLearning(ctx context.Context, owners collaborationOwners, learning conversationLearning) {
	if learning.hosted != nil {
		go runHostedConversationLearning(ctx, learning)
	}
	runLearningLoop(ctx, learningPollBase, learningPollMax, func(callCtx context.Context) (string, error) {
		return collectConversationLearning(callCtx, owners, learning)
	})
}

func runHostedConversationLearning(ctx context.Context, learning conversationLearning) {
	runLearningLoop(ctx, learningPollBase, learningPollMax, func(callCtx context.Context) (string, error) {
		return "hosted_sources", learning.reconcileHosted(callCtx)
	})
}

// collectConversationLearning 保留失败引用供下一轮重试，并继续采集其他运行环境。
// 返回稳定阶段名和失败原因；调用者只记录分类，依赖错误可能含正文或凭据，禁止直接输出。
func collectConversationLearning(ctx context.Context, owners collaborationOwners, learning conversationLearning) (string, error) {
	records, err := owners.ListPersonalEnvironments(ctx)
	joined := err
	for _, record := range records {
		if ctx.Err() != nil {
			return "collect_sources", ctx.Err()
		}
		if record.DeletedAt != nil || record.DesiredState != developmentenvironment.DesiredRunning {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		joined = errors.Join(joined, learning.reconcile(callCtx, record.UserID))
		cancel()
	}

	if err != nil {
		return "list_environments", joined
	}
	return "collect_sources", joined
}

// observeConversationLearning 仅在失败分类变化或恢复时记录，持续故障不每五秒刷屏。
// 例如上游返回含 token 的错误，只输出 dependency_failure；随后成功输出恢复事件。
func observeConversationLearning(logger *slog.Logger, previous, stage string, err error) string {
	if err == nil {
		if previous != "" {
			logger.Info("conversation learning collection recovered", "previous_failure", previous)
		}
		return ""
	}
	kind := "dependency_failure"
	switch {
	case errors.Is(err, employee.ErrPersonalCredentialRequired):
		kind = "personal_credential_required"
	case errors.Is(err, context.DeadlineExceeded):
		kind = "timeout"
	case errors.Is(err, context.Canceled):
		kind = "canceled"
	case errors.Is(err, personalmemory.ErrForbidden), errors.Is(err, workspaceagent.ErrForbidden):
		kind = "access_denied"
	case errors.Is(err, personalmemory.ErrRevisionConflict):
		kind = "revision_conflict"
	}
	failure := stage + ":" + kind
	if failure != previous {
		logger.Warn("conversation learning collection failed; pending references retained for retry", "stage", stage, "failure_kind", kind)
	}
	return failure
}

func olderMemorySource(detail workspaceagent.ConversationDetail, turnID string, since time.Time) bool {
	for _, turn := range detail.Turns {
		if turn.ID == turnID {
			return turn.CreatedAt.Before(since)
		}
	}
	return true
}
