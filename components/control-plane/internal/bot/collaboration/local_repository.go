package collaboration

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type LocalTransport interface {
	CallAgentConversation(context.Context, string, api.Request) (api.Response, error)
}

// LocalRepository retains only credential infrastructure in the platform. All
// recommendations, members and member events live beside the native sessions.
type LocalRepository struct {
	Repository
	Transport LocalTransport
}

func localJSON(v any, private map[string]any) json.RawMessage {
	b, _ := json.Marshal(v)
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	for k, v := range private {
		fields[k] = v
	}
	b, _ = json.Marshal(fields)
	return b
}
func localSession(s Session) json.RawMessage {
	return localJSON(s, map[string]any{"_invocationTurnId": s.LastInvocationTurnID})
}
func restoreSession(b json.RawMessage, s *Session) error {
	var p struct {
		TurnID string `json:"_invocationTurnId"`
	}
	if err := json.Unmarshal(b, s); err != nil {
		return err
	}
	_ = json.Unmarshal(b, &p)
	s.LastInvocationTurnID = p.TurnID
	return nil
}
func restoreRecommendation(b json.RawMessage, r *Recommendation) error {
	var p struct {
		Key string `json:"_idempotencyKey"`
	}
	if err := json.Unmarshal(b, r); err != nil {
		return err
	}
	_ = json.Unmarshal(b, &p)
	r.IdempotencyKey = p.Key
	return nil
}
func (r *LocalRepository) call(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
	if user == "" {
		p, ok := iam.PrincipalFromContext(ctx)
		if !ok || p.SubjectID == "" {
			return nil, ErrForbidden
		}
		user = p.SubjectID
	}
	if r.Transport == nil {
		return nil, errors.New("Agent Server unavailable")
	}
	reply, err := r.Transport.CallAgentConversation(ctx, user, q)
	if err != nil {
		return nil, err
	}
	switch reply.Error {
	case "":
		return reply.Data, nil
	case "not_found":
		return nil, ErrNotFound
	case "conflict", "turn_active":
		return nil, ErrConflict
	case "forbidden":
		return nil, ErrForbidden
	default:
		return nil, ErrInvalid
	}
}
func (r *LocalRepository) CreateRecommendation(ctx context.Context, v Recommendation, e Event) (Recommendation, error) {
	b, err := r.call(ctx, v.UserID, api.Request{Operation: "members.recommend", WorkspaceID: v.WorkspaceID, ConversationID: v.ConversationID, Collaboration: &api.Collaboration{Value: localJSON(v, map[string]any{"_idempotencyKey": v.IdempotencyKey}), Event: localJSON(e, nil), Key: v.IdempotencyKey}})
	if errors.Is(err, ErrConflict) {
		old, e := r.FindRecommendationByKey(ctx, v.UserID, v.WorkspaceID, v.IdempotencyKey)
		if e == nil && sameRecommendationRequest(old, v) {
			return old, nil
		}
	}
	if err != nil {
		return Recommendation{}, err
	}
	var out Recommendation
	err = restoreRecommendation(b, &out)
	return out, err
}
func (r *LocalRepository) FindRecommendationByKey(ctx context.Context, user, ws, key string) (Recommendation, error) {
	b, err := r.call(ctx, user, api.Request{Operation: "members.find", WorkspaceID: ws, Collaboration: &api.Collaboration{Key: key}})
	if err != nil {
		return Recommendation{}, err
	}
	var out Recommendation
	err = restoreRecommendation(b, &out)
	return out, err
}
func (r *LocalRepository) GetRecommendation(ctx context.Context, id string) (Recommendation, error) {
	b, err := r.call(ctx, "", api.Request{Operation: "members.get", Collaboration: &api.Collaboration{Kind: "recommendation", ID: id}})
	if err != nil {
		return Recommendation{}, err
	}
	var out Recommendation
	err = restoreRecommendation(b, &out)
	return out, err
}
func (r *LocalRepository) GetSession(ctx context.Context, id string) (Session, error) {
	b, err := r.call(ctx, "", api.Request{Operation: "members.get", Collaboration: &api.Collaboration{Kind: "member", ID: id}})
	if err != nil {
		return Session{}, err
	}
	var out Session
	err = restoreSession(b, &out)
	return out, err
}
func (r *LocalRepository) DecideRecommendation(ctx context.Context, id, user string, revision uint64, status RecommendationStatus, session Session, event Event) (Recommendation, *Session, error) {
	current, err := r.GetRecommendation(iam.WithPrincipal(ctx, iam.Principal{SubjectID: user}), id)
	if err != nil {
		return Recommendation{}, nil, err
	}
	var child json.RawMessage
	if status == RecommendationConfirmed {
		child = localSession(session)
	}
	b, err := r.call(ctx, user, api.Request{Operation: "members.decide", WorkspaceID: current.WorkspaceID, ConversationID: current.ConversationID, Collaboration: &api.Collaboration{ID: id, Revision: revision, Status: string(status), Session: child, Event: localJSON(event, nil)}})
	if err != nil {
		return Recommendation{}, nil, err
	}
	var result struct {
		Recommendation json.RawMessage
		Session        json.RawMessage
	}
	if json.Unmarshal(b, &result) != nil {
		return Recommendation{}, nil, ErrInvalid
	}
	var rec Recommendation
	if err = restoreRecommendation(result.Recommendation, &rec); err != nil {
		return rec, nil, err
	}
	if status != RecommendationConfirmed {
		return rec, nil, nil
	}
	var out Session
	err = restoreSession(result.Session, &out)
	return rec, &out, err
}
func (r *LocalRepository) ListConversation(ctx context.Context, user, ws, id string) (ConversationState, error) {
	b, err := r.call(ctx, user, api.Request{Operation: "members.list", WorkspaceID: ws, ConversationID: id, Collaboration: &api.Collaboration{}})
	if err != nil {
		return ConversationState{}, err
	}
	var raw struct {
		Sessions, Recommendations []json.RawMessage
		Events                    []Event
	}
	if err = json.Unmarshal(b, &raw); err != nil {
		return ConversationState{}, err
	}
	out := ConversationState{Sessions: []Session{}, Recommendations: []Recommendation{}, Events: raw.Events}
	for _, b := range raw.Sessions {
		var s Session
		if err = restoreSession(b, &s); err != nil {
			return out, err
		}
		out.Sessions = append(out.Sessions, s)
	}
	for _, b := range raw.Recommendations {
		var r Recommendation
		if err = restoreRecommendation(b, &r); err != nil {
			return out, err
		}
		out.Recommendations = append(out.Recommendations, r)
	}
	return out, nil
}
func (r *LocalRepository) UpdateSession(ctx context.Context, s Session, expected uint64, event Event) (Session, error) {
	b, err := r.call(ctx, s.UserID, api.Request{Operation: "members.update", WorkspaceID: s.WorkspaceID, ConversationID: s.ConversationID, Collaboration: &api.Collaboration{ID: s.ID, Value: localSession(s), Revision: expected, Event: localJSON(event, nil)}})
	if err != nil {
		return Session{}, err
	}
	var out Session
	err = restoreSession(b, &out)
	return out, err
}
func (r *LocalRepository) ListWorkingManagedSessions(context.Context, string, int) ([]Session, error) {
	return []Session{}, nil
}

func (r *LocalRepository) DirectDispatch(ctx context.Context, user, ws, conv, key string, dispatch api.DirectDispatch) (api.DirectDispatchReceipt, error) {
	b, err := r.call(ctx, user, api.Request{Operation: "members.dispatch", WorkspaceID: ws, ConversationID: conv, IdempotencyKey: key, Collaboration: &api.Collaboration{Dispatch: &dispatch}})
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	var out api.DirectDispatchReceipt
	if json.Unmarshal(b, &out) != nil {
		return out, ErrInvalid
	}
	return out, nil
}

func (r *LocalRepository) FailDirectDispatch(ctx context.Context, user, ws, conv, turnID, code string) error {
	_, err := r.call(ctx, user, api.Request{Operation: "members.dispatch.fail", WorkspaceID: ws, ConversationID: conv, TurnID: turnID, Status: code})
	return err
}

func (r *LocalRepository) ClaimMemberInvocationResumes(ctx context.Context, user string) ([]api.MemberInvocationResumeClaim, error) {
	b, err := r.call(ctx, user, api.Request{Operation: api.OperationMemberInvocationResumeClaim})
	if err != nil {
		return nil, err
	}
	var claims []api.MemberInvocationResumeClaim
	if json.Unmarshal(b, &claims) != nil {
		return nil, ErrInvalid
	}
	return claims, nil
}
