package collaboration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// TemporaryAgent is a conversation-local definition, not an Agent Hub asset.
// It cannot request capabilities, credentials or a global memory namespace.
type TemporaryAgent struct {
	DisplayName  string `json:"displayName"`
	Instructions string `json:"instructions"`
}

func (s *Service) recommendTemporary(ctx context.Context, principal identity.Principal, request RecommendRequest) (Recommendation, error) {
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Recommendation{}, ErrForbidden
	}
	definition := request.TemporaryAgent
	if definition == nil || request.AssetID != "" || request.ReleaseVersion != "" || strings.TrimSpace(request.ConversationID) == "" || strings.TrimSpace(request.IdempotencyKey) == "" || strings.TrimSpace(request.Reason) == "" || len(request.Reason) > maxReasonLength {
		return Recommendation{}, ErrInvalid
	}
	name, prompt := strings.TrimSpace(definition.DisplayName), strings.TrimSpace(definition.Instructions)
	if name == "" || utf8.RuneCountInString(name) > 160 || prompt == "" || utf8.RuneCountInString(prompt) > 16000 {
		return Recommendation{}, ErrInvalid
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Recommendation{}, err
	}
	raw, _ := json.Marshal(TemporaryAgent{DisplayName: name, Instructions: prompt})
	digest := sha256.Sum256(raw)
	hash := hex.EncodeToString(digest[:])
	lock := AgentLock{IdentitySource: "temporary", ExecutionKind: assetlibrary.AgentExecutionManagedRole, WorkspaceID: request.WorkspaceID, DisplayName: name, ReleaseID: "temporary-" + hash[:32], ReleaseDigest: "sha256:" + hash, ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: prompt}}
	if existing, err := s.repository.FindRecommendationByKey(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey); err == nil {
		if existing.ConversationID != request.ConversationID || existing.Source != RecommendationByUser || existing.Reason != request.Reason || existing.Agent.IdentitySource != "temporary" || existing.Agent.ReleaseDigest != lock.ReleaseDigest {
			return Recommendation{}, ErrConflict
		}
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Recommendation{}, err
	}
	now := s.now().UTC()
	value := Recommendation{ID: uuid.NewString(), ConversationID: request.ConversationID, WorkspaceID: request.WorkspaceID, UserID: principal.SubjectID, Source: RecommendationByUser, Reason: request.Reason, Agent: lock, Status: RecommendationPending, Revision: 1, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now}
	event := Event{ID: uuid.NewString(), ConversationID: value.ConversationID, RecommendationID: value.ID, Type: EventRecommended, ActorUserID: principal.SubjectID, Data: json.RawMessage(`{"identitySource":"temporary"}`), OccurredAt: now}
	return s.repository.CreateRecommendation(ctx, value, event)
}
