package collaborationtest

import (
	"context"
	"sort"
	"sync"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
)

type MemoryRepository struct {
	mu              sync.RWMutex
	recommendations map[string]collaboration.Recommendation
	sessions        map[string]collaboration.Session
	events          map[string][]collaboration.Event
	credentials     map[string]collaboration.CredentialRecord
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		recommendations: map[string]collaboration.Recommendation{},
		sessions:        map[string]collaboration.Session{},
		events:          map[string][]collaboration.Event{},
		credentials:     map[string]collaboration.CredentialRecord{},
	}
}

func (r *MemoryRepository) FindEmployeeSnapshot(ctx context.Context, owner, workspace, id, snapshot string) (collaboration.AgentLock, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.AgentLock{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, value := range r.recommendations {
		if value.UserID == owner && value.WorkspaceID == workspace && value.Agent.IdentitySource == "employee" && value.Agent.AssetID == id && value.Agent.ReleaseID == snapshot {
			return collaboration.CloneAgentLock(value.Agent), nil
		}
	}
	return collaboration.AgentLock{}, collaboration.ErrNotFound
}

func (r *MemoryRepository) ListCredentials(ctx context.Context, userID, workspaceID, assetID string) ([]collaboration.CredentialRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []collaboration.CredentialRecord{}
	for _, value := range r.credentials {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.AgentAssetID == assetID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Scheme < values[j].Scheme })
	return values, nil
}

func (r *MemoryRepository) GetCredential(ctx context.Context, userID, workspaceID, assetID, scheme string) (collaboration.CredentialRecord, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.CredentialRecord{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.credentials[credentialKey(userID, workspaceID, assetID, scheme)]
	if !ok {
		return collaboration.CredentialRecord{}, collaboration.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveCredential(ctx context.Context, value collaboration.CredentialRecord, expected uint64) (collaboration.CredentialRecord, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.CredentialRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := credentialKey(value.UserID, value.WorkspaceID, value.AgentAssetID, value.Scheme)
	current, exists := r.credentials[key]
	if expected == 0 && exists || expected > 0 && (!exists || current.Revision != expected) {
		return collaboration.CredentialRecord{}, collaboration.ErrConflict
	}
	value.Revision = expected + 1
	r.credentials[key] = value
	return value, nil
}

func (r *MemoryRepository) DeleteCredential(ctx context.Context, userID, workspaceID, assetID, scheme string, expected uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := credentialKey(userID, workspaceID, assetID, scheme)
	value, exists := r.credentials[key]
	if !exists {
		return collaboration.ErrNotFound
	}
	if value.Revision != expected {
		return collaboration.ErrConflict
	}
	delete(r.credentials, key)
	return nil
}

func credentialKey(userID, workspaceID, assetID, scheme string) string {
	return userID + "\x00" + workspaceID + "\x00" + assetID + "\x00" + scheme
}

func (r *MemoryRepository) CreateRecommendation(ctx context.Context, value collaboration.Recommendation, event collaboration.Event) (collaboration.Recommendation, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Recommendation{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.recommendations {
		if existing.UserID == value.UserID && existing.WorkspaceID == value.WorkspaceID && existing.IdempotencyKey == value.IdempotencyKey {
			if sameRecommendationRequest(existing, value) {
				return collaboration.CloneRecommendation(existing), nil
			}
			return collaboration.Recommendation{}, collaboration.ErrConflict
		}
	}
	if _, exists := r.recommendations[value.ID]; exists {
		return collaboration.Recommendation{}, collaboration.ErrConflict
	}
	r.recommendations[value.ID] = collaboration.CloneRecommendation(value)
	r.events[value.ConversationID] = append(r.events[value.ConversationID], collaboration.CloneEvent(event))
	return collaboration.CloneRecommendation(value), nil
}

func (r *MemoryRepository) FindRecommendationByKey(ctx context.Context, userID, workspaceID, key string) (collaboration.Recommendation, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Recommendation{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, value := range r.recommendations {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.IdempotencyKey == key {
			return collaboration.CloneRecommendation(value), nil
		}
	}
	return collaboration.Recommendation{}, collaboration.ErrNotFound
}

func (r *MemoryRepository) GetRecommendation(ctx context.Context, id string) (collaboration.Recommendation, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Recommendation{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.recommendations[id]
	if !exists {
		return collaboration.Recommendation{}, collaboration.ErrNotFound
	}
	return collaboration.CloneRecommendation(value), nil
}

func canDecideRecommendation(current collaboration.Recommendation, userID string, expected uint64, status collaboration.RecommendationStatus) error {
	if current.UserID != userID {
		return collaboration.ErrForbidden
	}
	if current.Revision != expected || current.Status != collaboration.RecommendationPending {
		return collaboration.ErrConflict
	}
	if status != collaboration.RecommendationConfirmed && status != collaboration.RecommendationDismissed {
		return collaboration.ErrConflict
	}
	return nil
}

func (r *MemoryRepository) createConfirmedSessionLocked(recommendationID string, session collaboration.Session) (*collaboration.Session, error) {
	if session.ID == "" || session.RecommendationID != recommendationID {
		return nil, collaboration.ErrInvalid
	}
	if _, exists := r.sessions[session.ID]; exists {
		return nil, collaboration.ErrConflict
	}
	cloned := collaboration.CloneSession(session)
	r.sessions[session.ID] = cloned
	return &cloned, nil
}

func (r *MemoryRepository) DecideRecommendation(ctx context.Context, id, userID string, expected uint64, status collaboration.RecommendationStatus, session collaboration.Session, event collaboration.Event) (collaboration.Recommendation, *collaboration.Session, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Recommendation{}, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.recommendations[id]
	if !exists {
		return collaboration.Recommendation{}, nil, collaboration.ErrNotFound
	}
	if err := canDecideRecommendation(current, userID, expected, status); err != nil {
		return collaboration.Recommendation{}, nil, err
	}
	current.Status, current.Revision, current.UpdatedAt, current.DecidedAt = status, current.Revision+1, event.OccurredAt, &event.OccurredAt
	r.recommendations[id] = collaboration.CloneRecommendation(current)
	var created *collaboration.Session
	if status == collaboration.RecommendationConfirmed {
		var err error
		if created, err = r.createConfirmedSessionLocked(current.ID, session); err != nil {
			return collaboration.Recommendation{}, nil, err
		}
	}
	r.events[current.ConversationID] = append(r.events[current.ConversationID], collaboration.CloneEvent(event))
	return collaboration.CloneRecommendation(current), created, nil
}

func (r *MemoryRepository) GetSession(ctx context.Context, id string) (collaboration.Session, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Session{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.sessions[id]
	if !exists {
		return collaboration.Session{}, collaboration.ErrNotFound
	}
	return collaboration.CloneSession(value), nil
}

func isWorkingManagedSession(value collaboration.Session, afterID string) bool {
	if value.Status != collaboration.SessionWorking || value.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return false
	}
	if value.LastInvocationID == "" || value.LastInvocationTurnID == "" {
		return false
	}
	return afterID == "" || value.ID > afterID
}

func (r *MemoryRepository) ListWorkingManagedSessions(ctx context.Context, afterID string, limit int) ([]collaboration.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []collaboration.Session{}, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]collaboration.Session, 0, limit)
	for _, value := range r.sessions {
		if isWorkingManagedSession(value, afterID) {
			values = append(values, collaboration.CloneSession(value))
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	if len(values) > limit {
		values = values[:limit]
	}
	return values, nil
}

func (r *MemoryRepository) listConversationItemsLocked(userID, workspaceID, conversationID string) collaboration.ConversationState {
	state := collaboration.ConversationState{Recommendations: []collaboration.Recommendation{}, Sessions: []collaboration.Session{}, Events: []collaboration.Event{}}
	for _, value := range r.recommendations {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.ConversationID == conversationID {
			state.Recommendations = append(state.Recommendations, collaboration.CloneRecommendation(value))
		}
	}
	for _, value := range r.sessions {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.ConversationID == conversationID {
			state.Sessions = append(state.Sessions, collaboration.CloneSession(value))
		}
	}
	for _, value := range r.events[conversationID] {
		state.Events = append(state.Events, collaboration.CloneEvent(value))
	}
	return state
}

func (r *MemoryRepository) ListConversation(ctx context.Context, userID, workspaceID, conversationID string) (collaboration.ConversationState, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.ConversationState{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	state := r.listConversationItemsLocked(userID, workspaceID, conversationID)
	sort.Slice(state.Recommendations, func(i, j int) bool {
		return state.Recommendations[i].CreatedAt.Before(state.Recommendations[j].CreatedAt)
	})
	sort.Slice(state.Sessions, func(i, j int) bool { return state.Sessions[i].CreatedAt.Before(state.Sessions[j].CreatedAt) })
	return state, nil
}

func (r *MemoryRepository) UpdateSession(ctx context.Context, value collaboration.Session, expected uint64, event collaboration.Event) (collaboration.Session, error) {
	if err := ctx.Err(); err != nil {
		return collaboration.Session{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.sessions[value.ID]
	if !exists {
		return collaboration.Session{}, collaboration.ErrNotFound
	}
	if current.Revision != expected || value.Revision != expected+1 || current.UserID != value.UserID || current.WorkspaceID != value.WorkspaceID || current.ConversationID != value.ConversationID || current.Agent.ReleaseID != value.Agent.ReleaseID {
		return collaboration.Session{}, collaboration.ErrConflict
	}
	r.sessions[value.ID] = collaboration.CloneSession(value)
	r.events[value.ConversationID] = append(r.events[value.ConversationID], collaboration.CloneEvent(event))
	return collaboration.CloneSession(value), nil
}

func sameRecommendationRequest(left, right collaboration.Recommendation) bool {
	return left.ConversationID == right.ConversationID && left.TurnID == right.TurnID && left.Source == right.Source && left.Reason == right.Reason && left.Agent.ReleaseID == right.Agent.ReleaseID
}

func (r *MemoryRepository) MutateSessionsForTest(fn func(map[string]collaboration.Session)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r.sessions)
}
