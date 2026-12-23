package autopilot

import (
	"context"
	"time"
)

// Store defines persistent CRUD, immutable version publishing, and session history storage.
type Store interface {
	ListAgents(ctx context.Context, workspaceID string) ([]ManagedAgent, error)
	GetAgent(ctx context.Context, workspaceID, agentID string) (ManagedAgent, error)
	GetAgentBySlug(ctx context.Context, workspaceID, slug string) (ManagedAgent, error)
	SaveAgent(ctx context.Context, agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error)
	DeleteAgent(ctx context.Context, workspaceID, agentID string, deletedAt time.Time) error
	listAgentUsage(ctx context.Context, workspaceID, agentID string) ([]AgentUsage, error)
	listIdleAgentRunIDs(ctx context.Context, workspaceID, agentID string) ([]string, error)
	upsertIMBindingTx(ctx context.Context, workspaceID, agentID string, conn IMConnection, binding IMChannelBinding, updatedBy string, now time.Time) (IMConnection, ManagedAgent, error)
	setIMBindingStateTx(ctx context.Context, workspaceID, agentID, provider string, enabled bool, published bool, updatedBy string, now time.Time, build func(IMConnection, bool) IMChannelBinding) (IMConnection, ManagedAgent, error)
	unbindIMBindingTx(ctx context.Context, workspaceID, agentID, provider, updatedBy string, now time.Time) (ManagedAgent, error)

	PublishVersion(ctx context.Context, version ManagedAgentVersion) (ManagedAgentVersion, error)
	findPublication(ctx context.Context, cmd publicationCommand) (ManagedAgentVersion, error)
	publishRelease(ctx context.Context, cmd publicationCommand, version ManagedAgentVersion) (ManagedAgentVersion, error)
	listPublishedAgents(ctx context.Context, workspaceID, search string, after publishedCursor, limit int) ([]publishedAgentCandidate, error)
	getReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int) (ReleaseAvailability, error)
	setReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int, availability ReleaseAvailability) error
	GetVersion(ctx context.Context, workspaceID, agentID string, version int) (ManagedAgentVersion, error)
	LatestVersion(ctx context.Context, workspaceID, agentID string) (ManagedAgentVersion, error)
	ListVersions(ctx context.Context, workspaceID, agentID string) ([]ManagedAgentVersion, error)

	findAdmission(context.Context, sessionCommand) (Session, error)
	admitSession(context.Context, SessionOrchestrator, sessionAdmission) (Session, error)
	CreateSession(ctx context.Context, sess Session) (Session, error)
	GetSession(ctx context.Context, workspaceID, sessionID string) (Session, error)
	ListSessions(ctx context.Context, workspaceID, agentID string) ([]Session, error)
	AppendEvent(ctx context.Context, workspaceID string, evt SessionEvent) (SessionEvent, error)
	ListEvents(ctx context.Context, workspaceID, sessionID string) ([]SessionEvent, error)

	IMStore
}

// IMStore 定义托管 Agent IM Bot 连接、多副本租约、入站去重与会话路由持久化接口。
type IMStore interface {
	UpsertIMConnection(ctx context.Context, conn IMConnection) (IMConnection, error)
	GetIMConnection(ctx context.Context, connectionID string) (IMConnection, error)
	GetIMConnectionByAgentProvider(ctx context.Context, workspaceID, agentID, provider string) (IMConnection, error)
	ListActiveIMConnections(ctx context.Context) ([]IMConnection, error)
	SetIMConnectionEnabled(ctx context.Context, workspaceID, agentID, provider string, enabled bool, updatedBy string, now time.Time) (IMConnection, error)
	RevokeIMConnection(ctx context.Context, workspaceID, agentID, provider string, now time.Time) error
	RevokeAgentIMConnections(ctx context.Context, workspaceID, agentID string, now time.Time) error
	UpdateIMConnectionHealth(ctx context.Context, connectionID, health, reason string, now time.Time) (IMConnection, error)
	AcquireIMLease(ctx context.Context, connectionID, owner, token string, ttl time.Duration, now time.Time) (bool, error)
	ReleaseIMLease(ctx context.Context, connectionID, owner, token string) error
	RecordIMInboundEvent(ctx context.Context, connectionID, eventID string, now time.Time) (bool, error)
	GetIMRoute(ctx context.Context, connectionID, chatID, threadKey string) (IMRoute, error)
	SaveIMRoute(ctx context.Context, route IMRoute) error
	DeleteIMRoute(ctx context.Context, connectionID, chatID, threadKey string) error
}
