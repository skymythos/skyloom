package workspaceagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"regexp"
	"strings"
	"time"

	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type StartTurnRequest struct {
	MessageReference             *agentconversationv1.MessageReference
	ProjectRole                  string
	MCPSelection                 *artifactruntime.Selection `json:"mcpSelection,omitempty"`
	Thinking                     *agentbotv1.ThinkingSelection
	Instructions                 *InstructionSnapshot
	ProjectID                    string
	SkillReferences              []SkillReference
	WorkspaceID                  string
	UserID                       string
	ConversationID               string
	Text                         string
	IdempotencyKey               string
	PersonalMemorySnapshotID     string
	PersonalMemorySnapshotSHA256 string
	Model                        ModelLock
	DesignSession                *DesignSession
	ActionMode                   ActionMode
	WorkMode                     WorkMode
	ConversationType             ConversationType
	AssistantFeature             AssistantFeature
	CreateConversation           bool
	RequestedConversationID      string
	MessageID                    string
	AgentBotID                   string
	AgentBotRevision             uint64
	EnvironmentGeneration        uint64
	QuestionResponse             *QuestionResponse
	ApprovedToolGrants           []agentbotv1.ApprovedToolGrant
	RetryTurnID                  string
	RuntimeID                    string `json:"runtimeId,omitempty"`
	SuppressMemoryCapture        bool   `json:"suppressMemoryCapture,omitempty"`
}

type Service struct {
	repository Repository
	now        func() time.Time
}

type userQuestionRepository interface {
	ListUserQuestions(context.Context, string, string, string) ([]userquestionv1.Question, error)
	GetUserQuestion(context.Context, string, string, string, string) (userquestionv1.Question, error)
	RespondUserQuestion(context.Context, string, string, string, userquestionv1.RespondRequest) (userquestionv1.Question, error)
	DeliverUserQuestion(context.Context, string, string, string, userquestionv1.DeliverRequest) (userquestionv1.Question, error)
}

func (s *Service) userQuestions() (userQuestionRepository, error) {
	if s == nil {
		return nil, ErrCapabilityUnavailable
	}
	repository, ok := s.repository.(userQuestionRepository)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	return repository, nil
}

// PrepareConversation persists an Agent Session without accepting a message or
// creating a Turn. It is the explicit boundary used when a user confirms a
// collaboration team before the first task is submitted.
func (s *Service) PrepareConversation(ctx context.Context, conversation Conversation) (Conversation, error) {
	preparer, ok := s.repository.(interface {
		PrepareConversation(context.Context, Conversation) (Conversation, error)
	})
	if !ok {
		return Conversation{}, ErrCapabilityUnavailable
	}
	return preparer.PrepareConversation(ctx, conversation)
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}

// StartTurn accepts a user turn without waiting for a model. The repository
// atomically records the Conversation (if needed), message, Turn, Job and its
// first event, so a caller can safely retry with the same idempotency key.
func (s *Service) StartTurn(ctx context.Context, request StartTurnRequest) (Acceptance, error) {
	defer invalidateAdmissionReadScope(ctx)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.UserID = strings.TrimSpace(request.UserID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.Text = strings.TrimSpace(request.Text)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.PersonalMemorySnapshotID = strings.TrimSpace(request.PersonalMemorySnapshotID)
	request.PersonalMemorySnapshotSHA256 = strings.TrimSpace(request.PersonalMemorySnapshotSHA256)
	request.AgentBotID = strings.TrimSpace(request.AgentBotID)
	request.RetryTurnID = strings.TrimSpace(request.RetryTurnID)
	request.RuntimeID = strings.TrimSpace(request.RuntimeID)
	request.AssistantFeature = AssistantFeature(strings.TrimSpace(string(request.AssistantFeature)))
	request.QuestionResponse = normalizeQuestionResponse(request.QuestionResponse)
	if request.ConversationType == "" {
		request.ConversationType = ConversationTypeAgentSession
	}
	if request.ActionMode == "" && (request.ConversationID == "" || request.CreateConversation) {
		request.ActionMode = defaultConversationActionMode(request.ConversationType, VersionedActionMode{})
	}
	if request.WorkMode == "" {
		request.WorkMode = WorkModeDefault
	}
	if !validConversationProjectRole(request.ProjectRole, request.ProjectID) || request.WorkspaceID == "" || request.UserID == "" || request.Text == "" || !validChatMessageText(request.Text, request.ConversationType == ConversationTypeAssistantChat) || request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 || request.PersonalMemorySnapshotID == "" || !validSHA256(request.PersonalMemorySnapshotSHA256) || !validModelLock(request.Model) || !validDesignSession(request.DesignSession) || !validQuestionResponse(request.QuestionResponse) || request.ActionMode != "" && !ValidActionMode(request.ActionMode) || !ValidWorkMode(request.WorkMode) || request.WorkMode == WorkModePlan && request.ConversationType != ConversationTypeAgentSession || !ValidConversationType(request.ConversationType) || request.AssistantFeature != "" && (request.ConversationType != ConversationTypeAssistantChat || !ValidAssistantFeature(request.AssistantFeature)) || !validAgentSessionExecution(request) || request.RetryTurnID != "" && (request.ConversationID == "" || request.CreateConversation || request.QuestionResponse != nil) {
		return Acceptance{}, ErrInvalid
	}
	now := s.now().UTC()
	scopedInstructions, scopeErr := freezeKnowledgeRetrievalScope(request.Instructions, request.Text, request.ConversationType, now)
	if scopeErr != nil {
		return Acceptance{}, scopeErr
	}
	request.Instructions = scopedInstructions
	conversation := Conversation{ProjectRole: request.ProjectRole, ProjectID: request.ProjectID, ID: request.ConversationID, UserID: request.UserID, WorkspaceID: request.WorkspaceID, Type: request.ConversationType, RuntimeID: request.RuntimeID, UpdatedAt: now}
	if request.AssistantFeature != "" {
		conversation.AssistantFeatures = []AssistantFeature{request.AssistantFeature}
	}
	var err error
	create := conversation.ID == "" || request.CreateConversation
	if create {
		if conversation.ID == "" {
			conversation.ID, err = newID("chat-")
			if err != nil {
				return Acceptance{}, err
			}
		}
		conversationTitle := request.Text
		if request.ConversationType == ConversationTypeAssistantChat {
			conversationTitle = assistantMessageBody(conversationTitle)
		}
		conversation.Title = title(conversationTitle)
		conversation.CreatedAt = now
		conversation.ActionMode = request.ActionMode
		conversation.ActionModeRevision = 1
		conversation.AgentBotID = request.AgentBotID
		conversation.AgentBotRevision = request.AgentBotRevision
		conversation.EnvironmentGeneration = request.EnvironmentGeneration
		conversation.RuntimeID = request.RuntimeID
	}
	digest := computeTurnRequestSHA256(request)
	messageID := strings.TrimSpace(request.MessageID)
	if messageID == "" {
		messageID, err = newID("chat-message-")
		if err != nil {
			return Acceptance{}, err
		}
	}
	turnID := StableTurnID(request.UserID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType)
	runID, err := newID("agent-turn-job-")
	if err != nil {
		return Acceptance{}, err
	}
	message := Message{MessageReference: request.MessageReference, ID: messageID, ConversationID: conversation.ID, Role: "user", Text: request.Text, CreatedAt: now, TurnID: turnID, SkillReferences: cloneSkillReferences(request.SkillReferences)}
	turn := Turn{SuppressMemoryCapture: request.SuppressMemoryCapture, MCPSelection: cloneMCPSelection(request.MCPSelection), Thinking: cloneThinking(request.Thinking), Instructions: selectedSkillInstructions(request.Instructions, request.SkillReferences, now), ID: turnID, ConversationID: conversation.ID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, MessageID: message.ID, RetrySourceTurnID: request.RetryTurnID, PersonalMemorySnapshotID: request.PersonalMemorySnapshotID, PersonalMemorySnapshotSHA256: request.PersonalMemorySnapshotSHA256, RequestSHA256: digest, Model: request.Model, DesignSession: cloneDesignSession(request.DesignSession), WorkMode: request.WorkMode, Status: TurnQueued, Revision: 1, NextEventSequence: 1, CreatedAt: now, UpdatedAt: now}
	job := Job{RunID: runID, TurnID: turn.ID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, IdempotencyKey: request.IdempotencyKey, RequestSHA256: digest, State: JobQueued, AvailableAt: now, Checkpoint: json.RawMessage(`{}`), AcceptedAt: now, UpdatedAt: now}
	eventData, err := json.Marshal(struct {
		Status           string            `json:"status"`
		QuestionResponse *QuestionResponse `json:"questionResponse,omitempty"`
		AssistantFeature AssistantFeature  `json:"assistantFeature,omitempty"`
		ActionMode       ActionMode        `json:"actionMode,omitempty"`
	}{Status: "queued", QuestionResponse: request.QuestionResponse, AssistantFeature: request.AssistantFeature, ActionMode: request.ActionMode})
	if err != nil {
		return Acceptance{}, ErrInvalid
	}
	event := Event{TurnID: turn.ID, Sequence: 1, Type: EventTurnAccepted, Data: eventData, OccurredAt: now}
	return s.repository.Accept(ctx, AcceptRequest{ActionMode: request.ActionMode, Conversation: conversation, CreateConversation: create, QuestionResponse: request.QuestionResponse, ApprovedToolGrants: append([]agentbotv1.ApprovedToolGrant(nil), request.ApprovedToolGrants...), Message: message, Turn: turn, Job: job, InitialEvent: event})
}

func validAgentSessionExecution(request StartTurnRequest) bool {
	if request.AgentBotID == "" {
		return request.AgentBotRevision == 0 && request.EnvironmentGeneration == 0
	}
	return request.ConversationType == ConversationTypeAgentSession && request.AgentBotRevision > 0 && request.EnvironmentGeneration > 0
}

func validDesignSession(session *DesignSession) bool {
	if session == nil {
		return true
	}
	return strings.TrimSpace(session.ID) != "" && len(session.ID) <= 128 &&
		(session.AssetKind == DesignAssetFlow || session.AssetKind == DesignAssetWorkNode) &&
		strings.TrimSpace(session.AssetName) != "" && len(session.AssetName) <= 128 && session.BaseRevision > 0
}

func cloneDesignSession(session *DesignSession) *DesignSession {
	if session == nil {
		return nil
	}
	copy := *session
	return &copy
}

func (s *Service) ListConversations(ctx context.Context, userID, workspaceID string, conversationType ConversationType) ([]Conversation, error) {
	userID, workspaceID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" || (conversationType != "" && !ValidConversationType(conversationType)) {
		return nil, ErrInvalid
	}
	return s.repository.ListConversations(ctx, userID, workspaceID, conversationType)
}

// ListPersonalConversations 是个人聊天导航视图；群执行历史仍可用于员工经验和授权详情。
func (s *Service) ListPersonalConversations(ctx context.Context, userID, workspaceID string, kind ConversationType) ([]Conversation, error) {
	items, err := s.ListConversations(ctx, userID, workspaceID, kind)
	if err != nil {
		return nil, err
	}
	if filter, ok := s.repository.(interface {
		FilterPersonalConversations(context.Context, string, string, []Conversation) ([]Conversation, error)
	}); ok {
		items, err = filter.FilterPersonalConversations(ctx, strings.TrimSpace(userID), strings.TrimSpace(workspaceID), items)
		if err != nil {
			return nil, err
		}
	}
	return excludeArchivedConversations(items), nil
}

// FindAcceptance 按明确的会话类型查找已接受结果；空类型返回 ErrInvalid，不猜测存储位置。
// 同一幂等键已属于另一类型时返回 ErrIdempotencyConflict，避免把冲突当作首次创建。
func (s *Service) FindAcceptance(ctx context.Context, userID, workspaceID, idempotencyKey string, kind ConversationType) (Acceptance, error) {
	userID, workspaceID, idempotencyKey = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(idempotencyKey)
	if userID == "" || workspaceID == "" || idempotencyKey == "" || !ValidConversationType(kind) {
		return Acceptance{}, ErrInvalid
	}
	accepted, err := s.repository.FindAcceptance(ctx, workspaceID, userID, idempotencyKey, kind)
	if err != nil {
		return Acceptance{}, err
	}
	if accepted.Conversation.Type != kind {
		return Acceptance{}, ErrIdempotencyConflict
	}
	return accepted, nil
}

type conversationStateReader interface {
	GetConversationState(context.Context, string, string, string) (ConversationDetail, error)
}

func readRepositoryConversationState(ctx context.Context, repo Repository, userID, workspaceID, conversationID string) (ConversationDetail, error) {
	if reader, ok := repo.(conversationStateReader); ok {
		return reader.GetConversationState(ctx, userID, workspaceID, conversationID)
	}
	return repo.GetConversation(ctx, userID, workspaceID, conversationID)
}

func (s *Service) GetConversation(ctx context.Context, userID, workspaceID, conversationID string) (ConversationDetail, error) {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" || conversationID == "" {
		return ConversationDetail{}, ErrInvalid
	}
	detail, err := s.repository.GetConversation(ctx, userID, workspaceID, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	result := withMessageContent(detail)
	storeAdmissionState(ctx, userID, workspaceID, conversationID, result)
	return result, nil
}

func (s *Service) GetConversationState(ctx context.Context, userID, workspaceID, conversationID string) (ConversationDetail, error) {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" || conversationID == "" {
		return ConversationDetail{}, ErrInvalid
	}
	if cached, ok := lookupAdmissionState(ctx, userID, workspaceID, conversationID); ok {
		return cached, nil
	}
	detail, err := readRepositoryConversationState(ctx, s.repository, userID, workspaceID, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	result := withMessageContent(detail)
	storeAdmissionState(ctx, userID, workspaceID, conversationID, result)
	return result, nil
}

func (s *Service) GetConversationBinding(ctx context.Context, userID, conversationID string) (Conversation, error) {
	userID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(conversationID)
	if userID == "" || conversationID == "" {
		return Conversation{}, ErrInvalid
	}
	if cached, ok := lookupAdmissionBinding(ctx, userID, conversationID); ok {
		return cached, nil
	}
	binding, err := s.repository.GetConversationBinding(ctx, userID, conversationID)
	if err == nil {
		storeAdmissionBinding(ctx, userID, conversationID, binding)
	}
	return binding, err
}

func (s *Service) RenameConversation(ctx context.Context, userID, workspaceID, conversationID, value string) (Conversation, error) {
	userID, workspaceID, conversationID, value = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID), strings.TrimSpace(value)
	if userID == "" || workspaceID == "" || conversationID == "" || value == "" || len([]rune(value)) > 120 {
		return Conversation{}, ErrInvalid
	}
	return s.repository.RenameConversation(ctx, userID, workspaceID, conversationID, value, s.now().UTC())
}

func (s *Service) DeleteConversation(ctx context.Context, userID, workspaceID, conversationID string) error {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" || conversationID == "" {
		return ErrInvalid
	}
	return s.repository.DeleteConversation(ctx, userID, workspaceID, conversationID, s.now().UTC())
}

// SubscribeEvents replays and follows only events owned by the caller inside
// the requested Workspace and Conversation. The cursor is a durable global
// workspace-agent event cursor, not the per-Turn event sequence.
func (s *Service) SubscribeEvents(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64) (EventSubscription, error) {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" || conversationID == "" {
		return EventSubscription{}, ErrInvalid
	}
	return s.repository.SubscribeEvents(ctx, userID, workspaceID, conversationID, afterCursor)
}

func (s *Service) CancelTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, expectedRevision uint64) (Turn, Event, error) {
	userID, workspaceID, conversationID, turnID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID), strings.TrimSpace(turnID)
	if userID == "" || workspaceID == "" || conversationID == "" || turnID == "" || expectedRevision == 0 {
		return Turn{}, Event{}, ErrInvalid
	}
	return s.repository.Cancel(ctx, userID, workspaceID, conversationID, turnID, expectedRevision, s.now().UTC())
}

var chatCapabilityLinkPattern = regexp.MustCompile(`\[((?:\\.|[^\]])+)\]\(fusion-capability://(?:skill|mcp)/[^)\s]+\)`)

func stripChatCapabilityLinks(value string) string {
	if !strings.Contains(value, "fusion-capability://") {
		return value
	}
	cleaned := chatCapabilityLinkPattern.ReplaceAllStringFunc(value, func(match string) string {
		sub := chatCapabilityLinkPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		replacer := strings.NewReplacer(`\\`, `\`, `\[`, `[`, `\]`, `]`)
		return replacer.Replace(sub[1])
	})
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return strings.TrimSpace(value)
	}
	return cleaned
}

func title(value string) string {
	value = stripChatCapabilityLinks(value)
	runes := []rune(value)
	if len(runes) <= 40 {
		return value
	}
	return string(runes[:40])
}

func newID(prefix string) (string, error) {
	bytes := make([]byte, 12)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate workspace agent identifier: %w", err)
	}
	return prefix + hex.EncodeToString(bytes), nil
}

// StableTurnID 让渠道先持久化执行定位再开始模型，重投仍指向同一回合。
func StableTurnID(owner, workspace, key string, kind ConversationType) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + workspace + "\x00" + key + "\x00" + string(kind)))
	return "agent-turn-" + hex.EncodeToString(sum[:16])
}

func computeTurnRequestSHA256(request StartTurnRequest) string {
	digestConversationID := request.ConversationID
	if request.CreateConversation {
		digestConversationID = request.RequestedConversationID
	}
	digest := requestDigest(request.WorkspaceID, request.UserID, digestConversationID, request.Text, request.AgentBotID, request.RetryTurnID, request.RuntimeID, request.ConversationType, request.AssistantFeature, request.WorkMode, request.DesignSession, request.QuestionResponse)
	digest = skillRequestDigest(digest, request.SkillReferences)
	if request.Model.Source == PersonalChatModelSource {
		digest = projectRequestDigest(digest, "subscription:"+request.Model.ModelID)
	}
	if request.MessageReference != nil {
		digest = projectRequestDigest(digest, "message-reference:"+request.MessageReference.MessageID)
	}
	if request.MCPSelection != nil {
		value, _ := json.Marshal(request.MCPSelection)
		sum := sha256.Sum256([]byte(digest + string(value)))
		digest = hex.EncodeToString(sum[:])
	}
	if request.Thinking != nil {
		value, _ := json.Marshal(request.Thinking)
		sum := sha256.Sum256([]byte(digest + string(value)))
		digest = hex.EncodeToString(sum[:])
	}
	if request.ProjectRole != "" {
		digest = projectRequestDigest(digest, "role:"+request.ProjectRole)
	}
	if request.ProjectID != "" {
		digest = projectRequestDigest(digest, request.ProjectID)
	}
	return digest
}
