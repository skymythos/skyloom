package workspaceagent

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// ConversationPage 保留个人目录的完整计数，Items 仅包含请求页。
type ConversationPage struct {
	Items []Conversation
	Total int
}

type personalConversationPager interface {
	ListPersonalConversationPage(context.Context, string, string, ConversationType, api.ConversationListQuery) (ConversationPage, error)
}

// ListPersonalConversationsPage 先校验所有者/空间，再将页边界交给支持分页的仓储。
func (a *Application) ListPersonalConversationsPage(ctx context.Context, principal identity.Principal, workspace string, kind ConversationType, page, size int) (ConversationPage, error) {
	workspace = strings.TrimSpace(workspace)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspace) {
		return ConversationPage{}, ErrForbidden
	}
	return a.listPersonalConversationsPageWithFallback(ctx, principal, workspace, kind, page, size)
}

// ListPersonalConversationsPage 的页码从 1 开始；旧仓储仍按完整个人目录过滤后分页。
func (s *Service) ListPersonalConversationsPage(ctx context.Context, owner, workspace string, kind ConversationType, page, size int) (ConversationPage, error) {
	owner, workspace = strings.TrimSpace(owner), strings.TrimSpace(workspace)
	query, err := conversationListQuery(page, size)
	if err != nil || !validConversationListScope(owner, workspace, kind, query) {
		return ConversationPage{}, ErrInvalid
	}
	activeOnly := false
	query.Archived = &activeOnly
	if repository, ok := s.repository.(personalConversationPager); ok {
		return repository.ListPersonalConversationPage(ctx, owner, workspace, kind, query)
	}
	items, err := s.ListPersonalConversations(ctx, owner, workspace, kind)
	if err != nil {
		return ConversationPage{}, err
	}
	return sliceConversationPage(items, query), nil
}

func conversationListQuery(page, size int) (api.ConversationListQuery, error) {
	if page < 1 || size < 1 || size > api.MaxConversationListLimit || page-1 > (int(^uint(0)>>1)-size)/size {
		return api.ConversationListQuery{}, ErrInvalid
	}
	return api.ConversationListQuery{Offset: (page - 1) * size, Limit: size}, nil
}

func validConversationListScope(owner, workspace string, kind ConversationType, query api.ConversationListQuery) bool {
	return strings.TrimSpace(owner) != "" && strings.TrimSpace(workspace) != "" && (kind == "" || ValidConversationType(kind)) && query.Valid()
}

func sliceConversationPage(items []Conversation, query api.ConversationListQuery) ConversationPage {
	page := ConversationPage{Items: []Conversation{}, Total: len(items)}
	if query.Offset >= len(items) {
		return page
	}
	page.Items = items[query.Offset:min(query.Offset+query.Limit, len(items))]
	return page
}

func sortConversationDirectory(items []Conversation) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
}

func (a *Application) ListConversations(ctx context.Context, principal identity.Principal, workspaceID string, conversationType ConversationType) ([]Conversation, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	return a.turns.ListConversations(ctx, principal.SubjectID, workspaceID, conversationType)
}

func (a *Application) ListPersonalConversations(ctx context.Context, principal identity.Principal, workspaceID string, kind ConversationType) ([]Conversation, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	return a.listPersonalConversationsWithFallback(ctx, principal, workspaceID, kind)
}

func (a *Application) GetConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ConversationDetail, error) {
	detail, err := a.GetConversationEvidence(ctx, principal, workspaceID, conversationID)
	if err == nil {
		detail = a.enrichAuthorizationWaitEvents(ctx, principal, detail)
		detail.BuiltinEmployees = builtinEmployeeObservations(principal, detail.Conversation, detail.Turns)
		detail.ContextUsage = latestContextUsage(detail)
		detail.RuntimeUsage, err = a.runtimeUsage(ctx, principal, detail)
	}
	return detail, err
}

// GetConversationEvidence 按本人及 Workspace 权限读取持久来源，不召回记忆或生成用量展示，避免来源校验递归。
func (a *Application) GetConversationEvidence(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ConversationDetail, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ConversationDetail{}, ErrForbidden
	}
	return a.getConversationWithFallback(ctx, principal, workspaceID, conversationID, true, func() (ConversationDetail, error) {
		return a.turns.GetConversation(ctx, principal.SubjectID, workspaceID, conversationID)
	})
}

// ListHostedLearningHistory exposes owner-scoped terminal identifiers to the
// employee source scanner. It never returns messages or instruction bodies.
func (a *Application) ListHostedLearningHistory(ctx context.Context, principal identity.Principal, workspaceID, afterConversationID, afterTurnID string, limit int) ([]HostedLearningReference, error) {
	if a == nil || a.turns == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	repository, ok := a.turns.repository.(interface {
		ListHostedLearningHistory(context.Context, string, string, string, string, int) ([]HostedLearningReference, error)
	})
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	return repository.ListHostedLearningHistory(ctx, principal.SubjectID, workspaceID, afterConversationID, afterTurnID, limit)
}

func (a *Application) ListUserQuestions(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) ([]userquestionv1.Question, error) {
	workspaceID, conversationID = strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		if errors.Is(err, ErrSandboxWaking) {
			return []userquestionv1.Question{}, nil
		}
		return nil, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return nil, ErrCapabilityUnavailable
	}
	repository, err := a.turns.userQuestions()
	if err != nil {
		return nil, err
	}
	questions, qErr := repository.ListUserQuestions(ctx, principal.SubjectID, workspaceID, conversationID)
	if qErr != nil && a.canFallbackColdActionMode(ctx, principal, workspaceID, conversationID, qErr) {
		return []userquestionv1.Question{}, nil
	}
	return questions, qErr
}

func (a *Application) RespondUserQuestion(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, request userquestionv1.RespondRequest) (userquestionv1.Question, error) {
	workspaceID, conversationID = strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return userquestionv1.Question{}, ErrForbidden
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return userquestionv1.Question{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || userquestionv1.ValidateRespond(request) != nil {
		return userquestionv1.Question{}, ErrInvalid
	}
	repository, err := a.turns.userQuestions()
	if err != nil {
		return userquestionv1.Question{}, err
	}
	return repository.RespondUserQuestion(ctx, principal.SubjectID, workspaceID, conversationID, request)
}

func (a *Application) DeliverUserQuestion(ctx context.Context, principal identity.Principal, request DeliverUserQuestionRequest) (userquestionv1.Question, error) {
	if err := normalizeDeliverUserQuestionRequest(principal, &request); err != nil {
		return userquestionv1.Question{}, err
	}
	detail, err := a.GetConversation(ctx, principal, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return userquestionv1.Question{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return userquestionv1.Question{}, ErrInvalid
	}
	repository, err := a.turns.userQuestions()
	if err != nil {
		return userquestionv1.Question{}, err
	}
	question, err := repository.GetUserQuestion(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.QuestionID)
	if err != nil {
		return userquestionv1.Question{}, err
	}
	if err := validateDeliverableUserQuestion(question, request.ExpectedRevision); err != nil {
		return userquestionv1.Question{}, err
	}
	if question.DeliveryState == userquestionv1.DeliveryAccepted {
		return question, nil
	}
	prompt, err := userquestionv1.DeliveryPrompt(question)
	if err != nil {
		return userquestionv1.Question{}, ErrInvalid
	}
	accepted, err := a.SubmitTurn(ctx, principal, SubmitTurnRequest{
		WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ConversationType: ConversationTypeAgentSession,
		Text: prompt, IdempotencyKey: "question-delivery:" + question.ID,
	})
	if err != nil {
		return userquestionv1.Question{}, err
	}
	return repository.DeliverUserQuestion(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, userquestionv1.DeliverRequest{
		QuestionID: question.ID, State: userquestionv1.DeliveryAccepted, ExpectedRevision: request.ExpectedRevision,
		IdempotencyKey: request.IdempotencyKey, DeliveryTurnID: accepted.Turn.ID,
	})
}

func normalizeDeliverUserQuestionRequest(principal identity.Principal, request *DeliverUserQuestionRequest) error {
	request.WorkspaceID, request.ConversationID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConversationID)
	request.QuestionID, request.IdempotencyKey = strings.TrimSpace(request.QuestionID), strings.TrimSpace(request.IdempotencyKey)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	if request.QuestionID == "" || request.IdempotencyKey == "" || request.ExpectedRevision == 0 {
		return ErrInvalid
	}
	return nil
}

func validateDeliverableUserQuestion(question userquestionv1.Question, expectedRevision uint64) error {
	deliverableState := question.State == userquestionv1.StateAnswered ||
		question.State == userquestionv1.StateDeclined ||
		question.State == userquestionv1.StateCancelled ||
		question.State == userquestionv1.StateTimedOut
	deliveryOpen := question.DeliveryState == userquestionv1.DeliveryPending ||
		question.DeliveryState == userquestionv1.DeliveryAccepted
	if question.WaitState != userquestionv1.WaitInterrupted || !deliveryOpen || !deliverableState {
		return ErrConflict
	}
	if question.DeliveryState == userquestionv1.DeliveryPending && question.Revision != expectedRevision {
		return ErrConflict
	}
	return nil
}

func (a *Application) RenameConversation(ctx context.Context, principal identity.Principal, request RenameConversationRequest) (Conversation, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Conversation{}, ErrForbidden
	}
	conv, err := a.turns.RenameConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.Title)
	if err != nil {
		return Conversation{}, err
	}
	if conv.Type == ConversationTypeAgentSession {
		a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, []Conversation{conv})
		if a.wakeStore != nil && conv.ProjectID != "" {
			_ = a.wakeStore.RenameCachedProjectThread(ctx, principal.SubjectID, request.WorkspaceID, conv.ProjectID, conv.ID, conv.Title, time.Now().UTC())
		}
	}
	return conv, nil
}

func (a *Application) DeleteConversation(ctx context.Context, principal identity.Principal, request DeleteConversationRequest) error {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	if err := a.turns.DeleteConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID); err != nil {
		return err
	}
	if a.authWaits != nil {
		_ = a.authWaits.CancelByConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	}
	a.removeConversationDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	return nil
}

// AuthorizeRoleAgentConversation is the narrow capability gate consumed by
// the Role Agent domain. Platform Assistant chats cannot recruit agents.
func (a *Application) AuthorizeRoleAgentConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	detail, err := a.GetConversation(ctx, principal, strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID))
	if err != nil {
		return err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return ErrCapabilityUnavailable
	}
	return nil
}

func (a *Application) FindTurnAcceptance(ctx context.Context, p identity.Principal, ws, key string) (Acceptance, error) {
	if !p.CanAccessWorkspace(ws) {
		return Acceptance{}, ErrForbidden
	}
	return a.turns.FindAcceptance(ctx, p.SubjectID, ws, key, ConversationTypeAgentSession)
}
