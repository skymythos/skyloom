package chattest

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type MemoryRepository struct {
	QueueStates          map[string]agentconversationv1.QueueState
	Mu                   sync.Mutex
	Conversations        map[string]workspaceagent.Conversation
	Messages             map[string]workspaceagent.Message
	Turns                map[string]workspaceagent.Turn
	Jobs                 map[string]workspaceagent.Job
	Events               map[string][]workspaceagent.Event
	Acceptances          map[string]workspaceagent.Acceptance
	queueSequences       map[string]uint64
	nextQueueSequence    uint64
	nextEventCursor      uint64
	subscribers          map[string]*memoryEventSubscriber
	MemoryEvidence       map[string]memoryEvidenceEntry
	userActionModes      map[string]workspaceagent.VersionedActionMode
	workspaceActionModes map[string]workspaceagent.VersionedActionMode
	executionPreferences map[string]workspaceagent.ExecutionPreferences
	contextResets        map[string]contextReset
	runtimeSettings      *workspaceagent.RuntimeSettings
}

type contextReset struct {
	ConversationID string
	ResetAt        time.Time
}

type memoryEvidenceEntry struct {
	value       workspaceagent.MemoryEvidenceDelivery
	state       string
	availableAt time.Time
	leaseOwner  string
	leaseUntil  time.Time
}

type memoryEventSubscriber struct {
	userID, workspaceID, conversationID string
	signal                              chan struct{}
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		QueueStates:          map[string]agentconversationv1.QueueState{},
		Conversations:        map[string]workspaceagent.Conversation{},
		Messages:             map[string]workspaceagent.Message{},
		Turns:                map[string]workspaceagent.Turn{},
		Jobs:                 map[string]workspaceagent.Job{},
		Events:               map[string][]workspaceagent.Event{},
		Acceptances:          map[string]workspaceagent.Acceptance{},
		queueSequences:       map[string]uint64{},
		subscribers:          map[string]*memoryEventSubscriber{},
		MemoryEvidence:       map[string]memoryEvidenceEntry{},
		userActionModes:      map[string]workspaceagent.VersionedActionMode{},
		workspaceActionModes: map[string]workspaceagent.VersionedActionMode{},
		executionPreferences: map[string]workspaceagent.ExecutionPreferences{},
		contextResets:        map[string]contextReset{},
	}
}

func executionPreferenceKey(userID, workspaceID string) string {
	return userID + "\x00" + workspaceID
}

func (r *MemoryRepository) GetUserExecutionPreferences(_ context.Context, userID, workspaceID string) (workspaceagent.ExecutionPreferences, error) {
	userID, workspaceID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return workspaceagent.ExecutionPreferences{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.executionPreferences == nil {
		return workspaceagent.ExecutionPreferences{}, nil
	}
	return workspaceagent.CloneExecutionPreferences(r.executionPreferences[executionPreferenceKey(userID, workspaceID)]), nil
}

func applyExecutionPreferenceUpdate(current *workspaceagent.ExecutionPreferences, normalized workspaceagent.UpdateExecutionPreferencesRequest) {
	if normalized.ClearDefaultRuntime {
		current.DefaultRuntimeID = ""
	} else if normalized.DefaultRuntimeID != "" {
		current.DefaultRuntimeID = normalized.DefaultRuntimeID
	}
	if normalized.ClearRuntimeModel {
		delete(current.RuntimeModels, normalized.RuntimeID)
		if len(current.RuntimeModels) == 0 {
			current.RuntimeModels = nil
		}
		if normalized.RuntimeID != workspaceagent.ProjectMainPreferenceKey {
			current.DefaultModelRef = nil
		}
	}
	if normalized.ModelRef != nil {
		copied := *normalized.ModelRef
		if normalized.RuntimeID != workspaceagent.ProjectMainPreferenceKey || current.DefaultModelRef == nil {
			current.DefaultModelRef = &copied
		}
		if current.RuntimeModels == nil {
			current.RuntimeModels = map[string]workspaceagent.ModelRef{}
		}
		current.RuntimeModels[normalized.RuntimeID] = copied
	}
	current.Revision++
}

func (r *MemoryRepository) UpdateUserExecutionPreferences(_ context.Context, userID string, request workspaceagent.UpdateExecutionPreferencesRequest) (workspaceagent.ExecutionPreferences, error) {
	normalizedUserID, normalized, err := workspaceagent.NormalizeUpdateExecutionPreferencesRequest(userID, request)
	if err != nil {
		return workspaceagent.ExecutionPreferences{}, err
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.executionPreferences == nil {
		r.executionPreferences = map[string]workspaceagent.ExecutionPreferences{}
	}
	key := executionPreferenceKey(normalizedUserID, normalized.WorkspaceID)
	current := workspaceagent.CloneExecutionPreferences(r.executionPreferences[key])
	applyExecutionPreferenceUpdate(&current, normalized)
	r.executionPreferences[key] = current
	return workspaceagent.CloneExecutionPreferences(current), nil
}

func (r *MemoryRepository) GetTurnActionMode(_ context.Context, userID, workspaceID, conversationID, turnID string) (workspaceagent.ActionMode, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	c, ok := r.Conversations[conversationID]
	turn, found := r.Turns[turnID]
	if !ok || !found || c.UserID != userID || c.WorkspaceID != workspaceID || turn.ConversationID != conversationID {
		return "", workspaceagent.ErrNotFound
	}
	for _, event := range r.Events[turnID] {
		if mode := workspaceagent.AcceptedActionMode(event); mode != "" {
			return mode, nil
		}
	}
	return "", nil
}

func (r *MemoryRepository) GetUserActionMode(_ context.Context, userID string) (workspaceagent.VersionedActionMode, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if value, ok := r.userActionModes[userID]; ok {
		return value, nil
	}
	return workspaceagent.VersionedActionMode{Mode: workspaceagent.ActionModeSmartApproval}, nil
}

func (r *MemoryRepository) UpdateUserActionMode(_ context.Context, userID string, mode workspaceagent.ActionMode, expected uint64) (workspaceagent.VersionedActionMode, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.userActionModes[userID]
	if current.Revision != expected {
		return workspaceagent.VersionedActionMode{}, workspaceagent.ErrConflict
	}
	current = workspaceagent.VersionedActionMode{Mode: mode, Revision: expected + 1}
	r.userActionModes[userID] = current
	return current, nil
}

func (r *MemoryRepository) GetWorkspaceActionMode(_ context.Context, workspaceID string) (workspaceagent.VersionedActionMode, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if value, ok := r.workspaceActionModes[workspaceID]; ok {
		return value, nil
	}
	return workspaceagent.VersionedActionMode{Mode: workspaceagent.ActionModeAutomatic}, nil
}

func (r *MemoryRepository) UpdateWorkspaceActionMode(_ context.Context, workspaceID string, mode workspaceagent.ActionMode, expected uint64) (workspaceagent.VersionedActionMode, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.workspaceActionModes[workspaceID]
	if current.Revision != expected {
		return workspaceagent.VersionedActionMode{}, workspaceagent.ErrConflict
	}
	current = workspaceagent.VersionedActionMode{Mode: mode, Revision: expected + 1}
	r.workspaceActionModes[workspaceID] = current
	return current, nil
}

func (r *MemoryRepository) UpdateConversationActionMode(_ context.Context, userID, workspaceID, conversationID string, mode workspaceagent.ActionMode, expected uint64) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current, ok := r.Conversations[conversationID]
	if !ok || current.UserID != userID || current.WorkspaceID != workspaceID {
		return workspaceagent.Conversation{}, workspaceagent.ErrNotFound
	}
	if current.ActionModeRevision != expected {
		return workspaceagent.Conversation{}, workspaceagent.ErrConflict
	}
	current.ActionMode, current.ActionModeRevision = mode, expected+1
	r.Conversations[conversationID] = current
	return current, nil
}

func validPreparedConversation(conversation workspaceagent.Conversation) bool {
	if conversation.ID == "" || conversation.UserID == "" || conversation.WorkspaceID == "" {
		return false
	}
	if conversation.Type != workspaceagent.ConversationTypeAgentSession || conversation.AgentBotID == "" {
		return false
	}
	if !workspaceagent.ValidAgentRuntime(conversation.RuntimeID) || !workspaceagent.ValidActionMode(conversation.ActionMode) {
		return false
	}
	return conversation.ActionModeRevision != 0 && conversation.AgentBotRevision != 0 && conversation.EnvironmentGeneration != 0
}

func samePreparedConversation(existing, next workspaceagent.Conversation) bool {
	return existing.UserID == next.UserID && existing.WorkspaceID == next.WorkspaceID &&
		existing.Type == next.Type && existing.RuntimeID == next.RuntimeID &&
		existing.AgentBotID == next.AgentBotID && existing.AgentBotRevision == next.AgentBotRevision &&
		existing.EnvironmentGeneration == next.EnvironmentGeneration
}

func (r *MemoryRepository) PrepareConversation(_ context.Context, conversation workspaceagent.Conversation) (workspaceagent.Conversation, error) {
	if !validPreparedConversation(conversation) {
		return workspaceagent.Conversation{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if existing, ok := r.Conversations[conversation.ID]; ok {
		if !samePreparedConversation(existing, conversation) {
			return workspaceagent.Conversation{}, workspaceagent.ErrConflict
		}
		return existing, nil
	}
	r.Conversations[conversation.ID] = conversation
	return conversation, nil
}

func (r *MemoryRepository) Accept(_ context.Context, request workspaceagent.AcceptRequest) (workspaceagent.Acceptance, error) {
	if !workspaceagent.ValidAccept(request) {
		return workspaceagent.Acceptance{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	key := AcceptanceKey(request.Job.WorkspaceID, request.Job.UserID, request.Job.IdempotencyKey)
	if existing, ok := r.Acceptances[key]; ok {
		if existing.Job.RequestSHA256 != request.Job.RequestSHA256 || request.ActionMode != "" && request.ActionMode != workspaceagent.AcceptanceActionMode(existing) {
			return workspaceagent.Acceptance{}, workspaceagent.ErrIdempotencyConflict
		}
		return CloneAcceptance(existing), nil
	}
	if err := r.prepareAcceptRetryLocked(&request); err != nil {
		return workspaceagent.Acceptance{}, err
	}
	if err := r.prepareAcceptConversationLocked(&request); err != nil {
		return workspaceagent.Acceptance{}, err
	}
	return r.commitAcceptedLocked(key, request), nil
}

func retryScopeMatches(current workspaceagent.Conversation, source workspaceagent.Turn, req *workspaceagent.AcceptRequest) bool {
	if current.UserID != req.Conversation.UserID || current.WorkspaceID != req.Conversation.WorkspaceID {
		return false
	}
	return source.UserID == req.Turn.UserID && source.WorkspaceID == req.Turn.WorkspaceID && source.ConversationID == req.Turn.ConversationID
}

func (r *MemoryRepository) retrySourceEligibleLocked(request *workspaceagent.AcceptRequest) (workspaceagent.Conversation, workspaceagent.Turn, bool) {
	current, exists := r.Conversations[request.Conversation.ID]
	source, ok := r.Turns[request.Turn.RetrySourceTurnID]
	if !exists || !ok || source.Status != workspaceagent.TurnFailed || !retryScopeMatches(current, source, request) {
		return workspaceagent.Conversation{}, workspaceagent.Turn{}, false
	}
	for _, turn := range r.Turns {
		if turn.RetrySourceTurnID == source.ID || (turn.ConversationID == source.ConversationID && (turn.Status == workspaceagent.TurnQueued || turn.Status == workspaceagent.TurnRunning)) {
			return workspaceagent.Conversation{}, workspaceagent.Turn{}, false
		}
	}
	return current, source, true
}

func (r *MemoryRepository) hasNewerUserMessageLocked(conversationID string, baseline time.Time, messageID string) bool {
	for _, candidate := range r.Messages {
		if candidate.ConversationID != conversationID || candidate.Role != "user" {
			continue
		}
		if candidate.CreatedAt.After(baseline) || (candidate.CreatedAt.Equal(baseline) && candidate.ID > messageID) {
			return true
		}
	}
	return false
}

func (r *MemoryRepository) retryMessageMatchesLocked(current workspaceagent.Conversation, source workspaceagent.Turn, expected workspaceagent.Message) (workspaceagent.Message, bool) {
	Turns, _ := r.questionContinuationStateLocked(current.ID)
	message, messageExists := r.Messages[source.MessageID]
	if len(Turns) == 0 || Turns[len(Turns)-1].ID != source.ID || !messageExists || message.Role != "user" {
		return workspaceagent.Message{}, false
	}
	if message.Text != expected.Text || !workspaceagent.SameSkillReferences(message.SkillReferences, expected.SkillReferences) {
		return workspaceagent.Message{}, false
	}
	if (current.ContextStartAt != nil && message.CreatedAt.Before(*current.ContextStartAt)) || r.hasNewerUserMessageLocked(source.ConversationID, message.CreatedAt, message.ID) {
		return workspaceagent.Message{}, false
	}
	return message, true
}

func (r *MemoryRepository) prepareAcceptRetryLocked(request *workspaceagent.AcceptRequest) error {
	if request.Turn.RetrySourceTurnID == "" {
		return nil
	}
	current, source, ok := r.retrySourceEligibleLocked(request)
	if !ok {
		return workspaceagent.ErrConflict
	}
	message, ok := r.retryMessageMatchesLocked(current, source, request.Message)
	if !ok {
		return workspaceagent.ErrConflict
	}
	request.Message = message
	request.Turn.MessageID = message.ID
	return nil
}

func (r *MemoryRepository) prepareAcceptConversationLocked(request *workspaceagent.AcceptRequest) error {
	if request.QuestionResponse != nil {
		if request.CreateConversation {
			return workspaceagent.ErrConflict
		}
		Turns, Events := r.questionContinuationStateLocked(request.Conversation.ID)
		if _, err := workspaceagent.ValidateQuestionContinuation(Turns, Events, request.QuestionResponse); err != nil {
			return err
		}
	}
	if request.CreateConversation {
		if _, exists := r.Conversations[request.Conversation.ID]; exists {
			return workspaceagent.ErrConflict
		}
		r.Conversations[request.Conversation.ID] = request.Conversation
		return nil
	}
	return r.updateExistingConversationOnAcceptLocked(request)
}

func (r *MemoryRepository) resolveAcceptRuntimeLocked(current *workspaceagent.Conversation, requestedRuntime string) error {
	if current.Type == workspaceagent.ConversationTypeAssistantChat && requestedRuntime != "" {
		return workspaceagent.ErrConflict
	}
	if current.RuntimeID == "" {
		current.RuntimeID = requestedRuntime
		return nil
	}
	if requestedRuntime != "" && current.RuntimeID != requestedRuntime {
		if !r.canSwitchPreparedRuntimeLocked(*current) {
			return workspaceagent.ErrConflict
		}
		current.RuntimeID = requestedRuntime
	}
	return nil
}

func (r *MemoryRepository) updateExistingConversationOnAcceptLocked(request *workspaceagent.AcceptRequest) error {
	current, ok := r.Conversations[request.Conversation.ID]
	if !ok || current.UserID != request.Conversation.UserID || current.WorkspaceID != request.Conversation.WorkspaceID {
		return workspaceagent.ErrNotFound
	}
	if err := r.resolveAcceptRuntimeLocked(&current, request.Conversation.RuntimeID); err != nil {
		return err
	}
	if request.ActionMode != "" && current.ActionMode != request.ActionMode {
		current.ActionMode = request.ActionMode
		current.ActionModeRevision++
	}
	current.AssistantFeatures = workspaceagent.AppendAssistantFeature(current.AssistantFeatures, workspaceagent.FirstAssistantFeature(request.Conversation.AssistantFeatures))
	current.UpdatedAt = request.Conversation.UpdatedAt
	r.Conversations[current.ID] = current
	request.Conversation = current
	return nil
}

func (r *MemoryRepository) commitAcceptedLocked(key string, request workspaceagent.AcceptRequest) workspaceagent.Acceptance {
	if request.Turn.RetrySourceTurnID == "" {
		request.Message.SkillReferences = workspaceagent.CloneSkillReferences(request.Message.SkillReferences)
		r.Messages[request.Message.ID] = request.Message
	}
	request.Turn = CloneTurn(request.Turn)
	r.Turns[request.Turn.ID] = request.Turn
	r.Jobs[request.Job.RunID] = request.Job
	r.nextQueueSequence++
	r.queueSequences[request.Job.RunID] = r.nextQueueSequence
	initialEvent := r.AssignCursorLocked(workspaceagent.FreezeAcceptedActionMode(request.InitialEvent, request.Conversation.ActionMode))
	r.Events[request.Turn.ID] = []workspaceagent.Event{initialEvent}
	r.PublishLocked(initialEvent)
	accepted := workspaceagent.Acceptance{Conversation: request.Conversation, Message: request.Message, Turn: request.Turn, Job: request.Job, Events: []workspaceagent.Event{cloneEvent(initialEvent)}}
	r.Acceptances[key] = CloneAcceptance(accepted)
	return CloneAcceptance(accepted)
}

func (r *MemoryRepository) questionContinuationStateLocked(conversationID string) ([]workspaceagent.Turn, []workspaceagent.Event) {
	Turns := make([]workspaceagent.Turn, 0)
	sequences := make(map[string]uint64)
	for runID, job := range r.Jobs {
		turn, ok := r.Turns[job.TurnID]
		if !ok || turn.ConversationID != conversationID {
			continue
		}
		Turns = append(Turns, CloneTurn(turn))
		sequences[turn.ID] = r.queueSequences[runID]
	}
	sort.Slice(Turns, func(i, j int) bool { return sequences[Turns[i].ID] < sequences[Turns[j].ID] })
	Events := make([]workspaceagent.Event, 0)
	for _, turn := range Turns {
		for _, event := range r.Events[turn.ID] {
			Events = append(Events, cloneEvent(event))
		}
	}
	sort.Slice(Events, func(i, j int) bool { return Events[i].Cursor < Events[j].Cursor })
	return Turns, Events
}

func (r *MemoryRepository) FindAcceptance(_ context.Context, workspaceID, userID, idempotencyKey string, kind workspaceagent.ConversationType) (workspaceagent.Acceptance, error) {
	if !workspaceagent.ValidConversationType(kind) {
		return workspaceagent.Acceptance{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	accepted, exists := r.Acceptances[AcceptanceKey(workspaceID, userID, idempotencyKey)]
	if !exists {
		return workspaceagent.Acceptance{}, workspaceagent.ErrNotFound
	}
	if _, exists = r.Conversations[accepted.Conversation.ID]; !exists {
		return workspaceagent.Acceptance{}, workspaceagent.ErrNotFound
	}
	return CloneAcceptance(accepted), nil
}
