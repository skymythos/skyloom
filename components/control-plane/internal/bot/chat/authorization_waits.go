package workspaceagent

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

const (
	// AuthorizationWaitDefaultTTL bounds how long a suspended connector authorization wait can auto-wake.
	AuthorizationWaitDefaultTTL = 7 * 24 * time.Hour

	AuthorizationWaitStatePending    = "pending"
	AuthorizationWaitStateAuthorized = "authorized"
	AuthorizationWaitStateExpired    = "expired"
	AuthorizationWaitStateCancelled  = "cancelled"

	ConnectorKindGit       = "git"
	ConnectorKindLark      = "lark"
	ConnectorKindTracker   = "tracker"
	ConnectorKindCustomMCP = "custom_mcp"
)

// AuthorizationWaitRecord persists a durable wait for missing user connector authorization without holding secrets.
type AuthorizationWaitRecord struct {
	WaitID                   string           `json:"waitId"`
	UserID                   string           `json:"userId"`
	WorkspaceID              string           `json:"workspaceId"`
	ConversationID           string           `json:"conversationId"`
	ConversationType         ConversationType `json:"conversationType"`
	TurnID                   string           `json:"turnId"`
	NativeSessionID          string           `json:"nativeSessionId,omitempty"`
	WorkMode                 WorkMode         `json:"workMode,omitempty"`
	AgentBotID               string           `json:"agentBotId,omitempty"`
	RuntimeID                string           `json:"runtimeId,omitempty"`
	ConnectorKind            string           `json:"connectorKind"`
	ConnectorID              string           `json:"connectorId,omitempty"`
	Provider                 string           `json:"provider,omitempty"`
	Reason                   string           `json:"reason"`
	CredentialRevisionBefore int64            `json:"credentialRevisionBefore"`
	CredentialRevisionAfter  int64            `json:"credentialRevisionAfter"`
	State                    string           `json:"state"`
	ContinuationTurnID       string           `json:"continuationTurnId,omitempty"`
	Revision                 int64            `json:"revision"`
	ExpiresAt                time.Time        `json:"expiresAt"`
	CreatedAt                time.Time        `json:"createdAt"`
	UpdatedAt                time.Time        `json:"updatedAt"`
	AuthorizedAt             *time.Time       `json:"authorizedAt,omitempty"`
}

// ConnectorAuthorizationGrant describes a completed OAuth grant metadata event used to wake suspended turns.
type ConnectorAuthorizationGrant struct {
	UserID             string    `json:"userId"`
	WorkspaceID        string    `json:"workspaceId,omitempty"`
	ConnectorKind      string    `json:"connectorKind"`
	ConnectorID        string    `json:"connectorId,omitempty"`
	Provider           string    `json:"provider,omitempty"`
	CredentialRevision uint64    `json:"credentialRevision"`
	GrantedAt          time.Time `json:"grantedAt"`
}

// AuthorizationWaitStore persists and CAS-transitions connector authorization waits.
type AuthorizationWaitStore interface {
	RecordPending(context.Context, AuthorizationWaitRecord) (AuthorizationWaitRecord, error)
	MatchAndAuthorize(context.Context, ConnectorAuthorizationGrant) ([]AuthorizationWaitRecord, error)
	ListByConversation(context.Context, string, string, string) ([]AuthorizationWaitRecord, error)
	CancelByTurn(context.Context, string, string, string, string) error
	CancelByConversation(context.Context, string, string, string) error
	CancelWait(context.Context, string, int64) error
	SetContinuationTurn(context.Context, string, int64, string) error
}

// ShouldSuspendForAuthorization reports whether the reason represents a recoverable user OAuth wait.
func ShouldSuspendForAuthorization(reason string) bool {
	return reason == "authorization_required" || reason == "missing_scope"
}

// InferConnectorKind maps a structured authorization notification onto a canonical connector kind.
func InferConnectorKind(required clibroker.AuthorizationRequired) string {
	switch required.ConnectorKind {
	case ConnectorKindGit, ConnectorKindLark, ConnectorKindTracker, ConnectorKindCustomMCP:
		return required.ConnectorKind
	}
	switch required.Provider {
	case "github", "gitlab", "gitea":
		return ConnectorKindGit
	case "jira", "linear":
		return ConnectorKindTracker
	case "custom", "mcp":
		return ConnectorKindCustomMCP
	default:
		return ConnectorKindLark
	}
}

func validConnectorKind(kind string) bool {
	switch kind {
	case ConnectorKindGit, ConnectorKindLark, ConnectorKindTracker, ConnectorKindCustomMCP:
		return true
	default:
		return false
	}
}

func trimWaitRecordFields(record *AuthorizationWaitRecord) {
	record.UserID = strings.TrimSpace(record.UserID)
	record.WorkspaceID = strings.TrimSpace(record.WorkspaceID)
	record.ConversationID = strings.TrimSpace(record.ConversationID)
	record.TurnID = strings.TrimSpace(record.TurnID)
	record.ConnectorKind = strings.TrimSpace(record.ConnectorKind)
	record.ConnectorID = strings.TrimSpace(record.ConnectorID)
	record.Provider = strings.TrimSpace(record.Provider)
	record.Reason = strings.TrimSpace(record.Reason)
}

func validWaitRecordIdentity(record AuthorizationWaitRecord) bool {
	return record.UserID != "" &&
		record.WorkspaceID != "" &&
		record.ConversationID != "" &&
		record.TurnID != "" &&
		validConnectorKind(record.ConnectorKind) &&
		ShouldSuspendForAuthorization(record.Reason)
}

func applyWaitRecordDefaults(record *AuthorizationWaitRecord, now time.Time) {
	if record.ConversationType == "" {
		record.ConversationType = ConversationTypeAgentSession
	}
	if record.WorkMode == "" {
		record.WorkMode = WorkModeDefault
	}
	record.State = AuthorizationWaitStatePending
	record.Revision = 1
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	record.UpdatedAt = record.CreatedAt
	if record.ExpiresAt.IsZero() {
		record.ExpiresAt = record.CreatedAt.Add(AuthorizationWaitDefaultTTL)
	}
}

func normalizeWaitRecordForInsert(record AuthorizationWaitRecord, now time.Time) (AuthorizationWaitRecord, error) {
	trimWaitRecordFields(&record)
	if !validWaitRecordIdentity(record) {
		return AuthorizationWaitRecord{}, ErrInvalid
	}
	if record.WaitID == "" {
		id, err := newID("authwait-")
		if err != nil {
			return AuthorizationWaitRecord{}, err
		}
		record.WaitID = id
	}
	applyWaitRecordDefaults(&record, now)
	return record, nil
}

func normalizeGrant(grant ConnectorAuthorizationGrant, fallback time.Time) (ConnectorAuthorizationGrant, error) {
	grant.UserID = strings.TrimSpace(grant.UserID)
	grant.WorkspaceID = strings.TrimSpace(grant.WorkspaceID)
	grant.ConnectorKind = strings.TrimSpace(grant.ConnectorKind)
	grant.ConnectorID = strings.TrimSpace(grant.ConnectorID)
	grant.Provider = strings.TrimSpace(grant.Provider)
	if grant.UserID == "" || !validConnectorKind(grant.ConnectorKind) {
		return ConnectorAuthorizationGrant{}, ErrInvalid
	}
	if grant.GrantedAt.IsZero() {
		grant.GrantedAt = fallback
	}
	return grant, nil
}

func clampRevisionInt64(revision uint64) int64 {
	if revision > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(revision)
}

func grantMatchesScopeAndRevision(row AuthorizationWaitRecord, grant ConnectorAuthorizationGrant, now time.Time) bool {
	if row.State != AuthorizationWaitStatePending || !row.ExpiresAt.After(now) {
		return false
	}
	if row.UserID != grant.UserID || row.ConnectorKind != grant.ConnectorKind {
		return false
	}
	if grant.WorkspaceID != "" && row.WorkspaceID != grant.WorkspaceID {
		return false
	}
	afterRev := clampRevisionInt64(grant.CredentialRevision)
	return afterRev == 0 || afterRev > row.CredentialRevisionBefore
}

func grantMatchesLarkWait(row AuthorizationWaitRecord, grant ConnectorAuthorizationGrant) bool {
	if grant.Provider != "" && row.Provider == grant.Provider {
		return true
	}
	if row.Provider == "" && row.ConnectorID == "" {
		return true
	}
	return grant.ConnectorID != "" && row.ConnectorID == grant.ConnectorID
}

func grantMatchesWait(row AuthorizationWaitRecord, grant ConnectorAuthorizationGrant, now time.Time) bool {
	if !grantMatchesScopeAndRevision(row, grant, now) {
		return false
	}
	if grant.ConnectorKind == ConnectorKindLark {
		return grantMatchesLarkWait(row, grant)
	}
	return row.ConnectorID == "" || (grant.ConnectorID != "" && row.ConnectorID == grant.ConnectorID)
}
