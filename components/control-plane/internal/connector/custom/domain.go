// Package customconnector owns administrator-defined OAuth connectors and
// per-user credentials projected into Sandbox secret leases.
package customconnector

import (
	"context"
	"errors"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var (
	ErrInvalid           = errors.New("invalid custom connector request")
	ErrForbidden         = errors.New("custom connector operation is forbidden")
	ErrNotFound          = errors.New("custom connector not found")
	ErrRevisionConflict  = errors.New("custom connector revision conflict")
	ErrAuthorization     = errors.New("custom connector authorization is invalid or expired")
	ErrProvider          = errors.New("custom connector OAuth provider is unavailable")
	ErrSecretUnavailable = errors.New("custom connector secret is unavailable")
)

type Connector struct {
	ID                  string    `json:"id"`
	WorkspaceID         string    `json:"workspaceId"`
	Name                string    `json:"name"`
	Description         string    `json:"description"`
	EnvironmentName     string    `json:"environmentName"`
	AuthorizationURL    string    `json:"authorizationUrl"`
	TokenURL            string    `json:"tokenUrl"`
	ClientID            string    `json:"clientId"`
	Scopes              []string  `json:"scopes"`
	NotificationOrigins []string  `json:"notificationOrigins,omitempty"`
	Exposed             bool      `json:"exposed"`
	SecretConfigured    bool      `json:"secretConfigured"`
	CallbackURL         string    `json:"callbackUrl"`
	Revision            uint64    `json:"revision"`
	UpdatedBy           string    `json:"updatedBy"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// ClientSecret nil preserves the current encrypted value. A non-nil value is
// atomically set or rotated with the connector metadata CAS revision.
type SaveRequest struct {
	Connector        Connector `json:"connector"`
	ClientSecret     *string   `json:"clientSecret,omitempty"`
	ExpectedRevision uint64    `json:"expectedRevision"`
}

type DeleteRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ConnectorID      string `json:"connectorId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type BeginRequest struct {
	WorkspaceID string `json:"workspaceId"`
	ConnectorID string `json:"connectorId"`
	ReturnTo    string `json:"returnTo"`
}

type OAuthCallback struct {
	State string `json:"state"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

type AuthorizationRedirect struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type AuthorizationStatus struct {
	ConnectorID     string     `json:"connectorId"`
	WorkspaceID     string     `json:"workspaceId"`
	Name            string     `json:"name"`
	EnvironmentName string     `json:"environmentName"`
	Configured      bool       `json:"configured"`
	GrantedScopes   []string   `json:"grantedScopes"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	Revision        uint64     `json:"revision"`
	UpdatedAt       *time.Time `json:"updatedAt,omitempty"`
}

type FinishOutcome struct {
	WorkspaceID string
	ConnectorID string
	OwnerUserID string
	Revision    uint64
	ReturnTo    string
}

type (
	TokenEnvelope            = tokenEnvelope
	ConnectorRecord          = connectorRecord
	AuthorizationTransaction = authorizationTransaction
	AuthorizationRecord      = authorizationRecord
)

type tokenEnvelope struct {
	KeyVersion string
	Ciphertext string
}

type connectorRecord struct {
	Connector
	Secret tokenEnvelope
}

type authorizationTransaction struct {
	ID                    string
	StateHash             []byte
	Verifier              tokenEnvelope
	WorkspaceID           string
	ConnectorID           string
	ConnectorRevision     uint64
	AuthorizationRevision uint64
	OwnerUserID           string
	ReturnTo              string
	RedirectURI           string
	CreatedAt             time.Time
	ExpiresAt             time.Time
	ConsumedAt            *time.Time
}

type authorizationRecord struct {
	AuthorizationStatus
	OwnerUserID      string
	Token            tokenEnvelope
	RefreshStartedAt *time.Time
	ObservedAt       time.Time
}

type Repository interface {
	ListConnectors(context.Context, string, bool) ([]connectorRecord, error)
	GetConnector(context.Context, string, string) (connectorRecord, error)
	SaveConnector(context.Context, connectorRecord, *tokenEnvelope, uint64) (connectorRecord, error)
	DeleteConnector(context.Context, string, string, uint64) error
	CreateAuthorization(context.Context, authorizationTransaction) error
	ConsumeAuthorization(context.Context, []byte, time.Time) (authorizationTransaction, error)
	ListAuthorizations(context.Context, string, string) ([]authorizationRecord, error)
	GetAuthorization(context.Context, string, string, string) (authorizationRecord, error)
	SaveAuthorization(context.Context, authorizationRecord, uint64) (authorizationRecord, error)
	RevokeAuthorization(context.Context, string, string, string, uint64, time.Time) (authorizationRecord, error)
	ClaimRefresh(context.Context, authorizationRecord, time.Time) (bool, error)
}

type SecretCipher interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}

type TokenGrant struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	Scopes       []string
	ExpiresAt    *time.Time
}

type OAuthExchanger interface {
	Exchange(context.Context, Connector, string, string, string, string) (TokenGrant, error)
	Refresh(context.Context, Connector, string, string, string) (TokenGrant, error)
}

type Service interface {
	List(context.Context, identity.Principal, string) ([]Connector, error)
	ListAdmin(context.Context, identity.Principal, string) ([]Connector, error)
	Save(context.Context, identity.Principal, SaveRequest) (Connector, error)
	Delete(context.Context, identity.Principal, DeleteRequest) error
	Begin(context.Context, identity.Principal, BeginRequest) (AuthorizationRedirect, error)
	Finish(context.Context, OAuthCallback) (FinishOutcome, error)
	Status(context.Context, identity.Principal, string) ([]AuthorizationStatus, error)
	Revoke(context.Context, identity.Principal, string, string, uint64) (AuthorizationStatus, error)
	SelectedAuthorization(context.Context, identity.Principal, string, string) (SelectedConnection, error)
	ResolveSelected(context.Context, string, string, string) (SelectedConnection, sandbox.SecretMaterial, error)
}

// SelectedConnection 只投影选中连接的权威版本，不含 OAuth 凭据。
type SelectedConnection struct {
	ID                    string
	Revision              uint64
	AuthorizationRevision uint64
	EnvironmentName       string
}
