package collaboration

import "context"

// Repository owns recommendation, Session and audit changes. Confirm must
// transition a pending recommendation and create its Session atomically.
type Repository interface {
	CreateRecommendation(context.Context, Recommendation, Event) (Recommendation, error)
	FindRecommendationByKey(context.Context, string, string, string) (Recommendation, error)
	GetRecommendation(context.Context, string) (Recommendation, error)
	DecideRecommendation(context.Context, string, string, uint64, RecommendationStatus, Session, Event) (Recommendation, *Session, error)
	GetSession(context.Context, string) (Session, error)
	ListConversation(context.Context, string, string, string) (ConversationState, error)
	UpdateSession(context.Context, Session, uint64, Event) (Session, error)
	ListCredentials(context.Context, string, string, string) ([]credentialRecord, error)
	GetCredential(context.Context, string, string, string, string) (credentialRecord, error)
	SaveCredential(context.Context, credentialRecord, uint64) (credentialRecord, error)
	DeleteCredential(context.Context, string, string, string, string, uint64) error
}

// WorkingManagedSessionRepository is optional so repositories not used by the
// Control Plane reconciler do not need a background scan implementation. The
// cursor is an immutable Session ID; returned records are candidates only and
// Service.Poll reauthorizes every one.
type WorkingManagedSessionRepository interface {
	ListWorkingManagedSessions(context.Context, string, int) ([]Session, error)
}
