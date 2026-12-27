// Package enterpriseconnector owns enterprise sign-in and external document imports.
package enterpriseconnector

import (
	"context"
	"errors"
	"fmt"
	"time"

	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
)

var (
	ErrInvalid                = errors.New("invalid enterprise connector request")
	ErrNotFound               = errors.New("enterprise connector record not found")
	ErrForbidden              = errors.New("enterprise connector access is forbidden")
	ErrAuthorization          = errors.New("enterprise connector authorization is invalid or expired")
	ErrAuthorizationExpired   = fmt.Errorf("%w: authorization request is unavailable", ErrAuthorization)
	ErrAuthorizationDenied    = fmt.Errorf("%w: authorization was denied", ErrAuthorization)
	ErrProviderUnavailable    = errors.New("enterprise connector provider is unavailable")
	ErrConnectionRevoked      = errors.New("enterprise connector connection is revoked")
	ErrRevisionConflict       = errors.New("enterprise connector configuration revision conflict")
	ErrSecretUnavailable      = errors.New("enterprise connector configuration secret is unavailable")
	ErrIdentityRebindRequired = errors.New("enterprise connector identity rebind is required before provider activation")
	ErrCredentialsRejected    = errors.New("enterprise connector application credentials were rejected by the provider")
	ErrScopeMissing           = errors.New("enterprise connector application lacks a scope the provider requires")
	ErrIMApplicationClaimed   = errors.New("enterprise connector IM application is already bound to another agent")
)

type Purpose string

const (
	PurposeLogin        Purpose = "login"
	PurposeContentGrant Purpose = "content_grant"
	PurposeIdentityLink Purpose = "identity_link"
)

type ConnectionStatus string

const (
	ConnectionActive  ConnectionStatus = "active"
	ConnectionExpired ConnectionStatus = "expired"
	ConnectionRevoked ConnectionStatus = "revoked"
)

type SyncStatus string

const (
	SyncCreated   SyncStatus = "created"
	SyncUpdated   SyncStatus = "updated"
	SyncUnchanged SyncStatus = "unchanged"
	SyncFailed    SyncStatus = "failed"
)

// Principal is a narrow view of identity.Principal for this module.
type Principal struct {
	SubjectID              string
	WorkspaceIDs           []string
	WorkspaceAdminIDs      []string
	OrganizationIDs        []string
	OrganizationAdminIDs   []string
	WorkspaceOrganizations map[string]string
	SystemAdmin            bool
}

func (p Principal) CanAccessOrganization(organizationID string) bool {
	if p.SystemAdmin {
		return true
	}
	for _, id := range p.OrganizationIDs {
		if id == organizationID {
			return true
		}
	}
	return false
}

func (p Principal) CanAdminOrganization(organizationID string) bool {
	if p.SystemAdmin {
		return true
	}
	for _, id := range p.OrganizationAdminIDs {
		if id == organizationID {
			return true
		}
	}
	return false
}

func (p Principal) CanAdminWorkspace(workspaceID string) bool {
	for _, id := range p.WorkspaceAdminIDs {
		if id == workspaceID {
			return true
		}
	}
	return false
}

func (p Principal) CanAccessWorkspace(workspaceID string) bool {
	for _, id := range p.WorkspaceIDs {
		if id == workspaceID {
			return true
		}
	}
	return false
}

type BeginLoginRequest struct {
	OrganizationID string `json:"organizationId"`
	Provider       string `json:"provider"`
	ReturnTo       string `json:"returnTo"`
}

type BeginContentGrantRequest struct {
	OrganizationID string `json:"organizationId"`
	Provider       string `json:"provider"`
	WorkspaceID    string `json:"workspaceId"`
	ReturnTo       string `json:"returnTo"`
}

type BeginIdentityLinkRequest struct {
	OrganizationID   string `json:"organizationId"`
	Provider         string `json:"provider"`
	ReturnTo         string `json:"returnTo"`
	BrowserProofHash []byte `json:"-"`
}

type OAuthCallback struct {
	Provider     string `json:"-"`
	State        string `json:"state"`
	Code         string `json:"code"`
	Error        string `json:"error"`
	BrowserProof string `json:"-"`
}

// AuthorizationOutcome 由已消费的 OAuth 事务决定用途；成员授权不包含登录会话。
type AuthorizationOutcome struct {
	Purpose      Purpose
	Login        LoginOutcome
	Connection   ContentConnection
	IdentityLink IdentityLinkOutcome
}

type AuthorizationRedirect struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type LoginOutcome struct {
	SessionToken string    `json:"-"`
	ExpiresAt    time.Time `json:"expiresAt"`
	UserID       string    `json:"userId"`
	ReturnTo     string    `json:"returnTo"`
}

type IdentityLinkOutcome struct {
	OrganizationID string `json:"organizationId"`
	Provider       string `json:"provider"`
	UserID         string `json:"userId"`
	ReturnTo       string `json:"returnTo"`
}

type ContentConnection struct {
	ID               string           `json:"id"`
	OrganizationID   string           `json:"organizationId"`
	Provider         string           `json:"provider"`
	WorkspaceID      string           `json:"workspaceId"`
	OwnerUserID      string           `json:"ownerUserId"`
	ExternalTenantID string           `json:"externalTenantId,omitempty"`
	AppID            string           `json:"appId,omitempty"`
	ExternalSubject  string           `json:"externalSubject,omitempty"`
	GrantedScopes    []string         `json:"grantedScopes"`
	Status           ConnectionStatus `json:"status"`
	ExpiresAt        *time.Time       `json:"expiresAt,omitempty"`
	CreatedAt        time.Time        `json:"createdAt"`
	UpdatedAt        time.Time        `json:"updatedAt"`
	RevokedAt        *time.Time       `json:"revokedAt,omitempty"`
	ReturnTo         string           `json:"-"`
	Revision         uint64           `json:"revision"`
}

type SyncURLRequest struct {
	ProjectID    string `json:"projectId"`
	ConnectionID string `json:"connectionId"`
	URL          string `json:"url"`
}

type ExternalDocumentRef struct {
	Provider           string `json:"provider"`
	ExternalDocumentID string `json:"externalDocumentId"`
	CanonicalURL       string `json:"canonicalUrl"`
	ExternalRevision   string `json:"externalRevision,omitempty"`
}

type SyncResult struct {
	Status           SyncStatus          `json:"status"`
	ConnectionID     string              `json:"connectionId"`
	ExternalDocument ExternalDocumentRef `json:"externalDocument"`
	KnowledgePageID  string              `json:"knowledgePageId"`
	Revision         uint64              `json:"revision"`
}

type SyncRun struct {
	ID           string
	ConnectionID string
	ProjectID    string
	DocumentID   string
	Status       SyncStatus
	Failure      string
	StartedAt    time.Time
	FinishedAt   time.Time
}

// Service 按事务用途隔离登录与成员授权；共用回调不改变会话和成员凭据的归属。
type Service interface {
	ListProviderStatuses(context.Context, string) []ProviderStatus
	BeginLogin(context.Context, BeginLoginRequest) (AuthorizationRedirect, error)
	BeginIdentityLink(context.Context, Principal, BeginIdentityLinkRequest) (AuthorizationRedirect, error)
	FinishLogin(context.Context, OAuthCallback) (LoginOutcome, error)
	FinishAuthorization(context.Context, OAuthCallback) (AuthorizationOutcome, error)
	BeginContentGrant(context.Context, Principal, BeginContentGrantRequest) (AuthorizationRedirect, error)
	FinishContentGrant(context.Context, OAuthCallback) (ContentConnection, error)
	ListConnections(context.Context, Principal, string) ([]ContentConnection, error)
	ListLarkCLIConnections(context.Context, Principal, string) ([]LarkCLIConnection, error)
	WithLarkCLICredential(context.Context, Principal, LarkCLIRequest, func(LarkCLIAccess) error) error

	RevokeConnection(context.Context, Principal, string) error
	SyncURL(context.Context, Principal, SyncURLRequest) (SyncResult, error)
	connectorbroker.Documents
	ListProviderConfigs(context.Context, Principal, string) ([]ProviderConfig, error)
	SaveProviderConfig(context.Context, Principal, SaveProviderConfigRequest) (ProviderConfig, error)
	ActivateProvider(context.Context, Principal, ActivateProviderRequest) (OrganizationIMPolicy, error)
	BootstrapProviderConfig(context.Context, BootstrapProviderConfigRequest) (ProviderConfig, bool, error)
	VerifyProviderCredentials(context.Context, Principal, VerifyProviderCredentialsRequest) (VerifiedTenant, error)
	ResolveMessageChannel(context.Context, string) (MessageChannelConfig, error)
}

type ProviderStatus struct {
	OrganizationID      string               `json:"organizationId"`
	ID                  string               `json:"id"`
	Name                string               `json:"name"`
	Enabled             bool                 `json:"enabled"`
	LoginEnabled        bool                 `json:"loginEnabled"`
	ContentGrantEnabled bool                 `json:"contentGrantEnabled"`
	MessageEnabled      bool                 `json:"messageEnabled"`
	Active              bool                 `json:"active"`
	Capabilities        ProviderCapabilities `json:"capabilities"`
}

type ProviderRegion string

const (
	ProviderRegionFeishu ProviderRegion = "feishu"
	ProviderRegionLark   ProviderRegion = "lark"
	ProviderRegionGlobal ProviderRegion = "global"
	ProviderRegionChina  ProviderRegion = "china"
)

// ProviderConfig is safe to return to administrators; secrets never serialize.
// ExternalTenantID is discovered for Lark/Feishu; others use admin input.
type ProviderConfig struct {
	OrganizationID          string               `json:"organizationId"`
	ID                      string               `json:"id"`
	Name                    string               `json:"name"`
	Region                  ProviderRegion       `json:"region"`
	AppID                   string               `json:"appId"`
	BotID                   string               `json:"botId,omitempty"`
	ExternalTenantID        string               `json:"externalTenantId"`
	PublicBaseURL           string               `json:"publicBaseUrl"`
	Capabilities            ProviderCapabilities `json:"capabilities"`
	LoginEnabled            bool                 `json:"loginEnabled"`
	ContentEnabled          bool                 `json:"contentEnabled"`
	LarkCLIEnabled          bool                 `json:"larkCLIEnabled"`
	MessageEnabled          bool                 `json:"messageEnabled"`
	AutoProvision           bool                 `json:"autoProvision"`
	SecretConfigured        bool                 `json:"secretConfigured"`
	BotTokenConfigured      bool                 `json:"botTokenConfigured,omitempty"`
	AppTokenConfigured      bool                 `json:"appTokenConfigured,omitempty"`
	SigningSecretConfigured bool                 `json:"signingSecretConfigured,omitempty"`
	BotSecretConfigured     bool                 `json:"botSecretConfigured,omitempty"`
	LoginCallbackURL        string               `json:"loginCallbackUrl"`
	Revision                uint64               `json:"revision"`
	UpdatedBy               string               `json:"updatedBy"`
	UpdatedAt               time.Time            `json:"updatedAt"`
	Active                  bool                 `json:"active"`
	PolicyRevision          uint64               `json:"policyRevision"`
}

// SaveProviderConfigRequest rotates non-nil secret fields atomically with Revision.
type SaveProviderConfigRequest struct {
	LarkCLIUnchanged bool           `json:"-"`
	Config           ProviderConfig `json:"config"`
	AppSecret        *string        `json:"appSecret,omitempty"`
	BotToken         *string        `json:"botToken,omitempty"`
	AppToken         *string        `json:"appToken,omitempty"`
	SigningSecret    *string        `json:"signingSecret,omitempty"`
	BotSecret        *string        `json:"botSecret,omitempty"`
	ExpectedRevision uint64         `json:"expectedRevision"`
}

type ActivateProviderRequest struct {
	OrganizationID   string `json:"organizationId"`
	Provider         string `json:"provider"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type OrganizationIMPolicy struct {
	OrganizationID string `json:"organizationId"`
	ActiveProvider string `json:"activeProvider"`
	// Disabled 是组织企业 IM 的显式停用开关（独立于 ActiveProvider 与 MessageEnabled）。
	Disabled  bool      `json:"disabled"`
	Revision  uint64    `json:"revision"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BootstrapProviderConfigRequest is an internal startup input. Bootstrap is
// create-only, so environment fallback can never overwrite an admin revision.
type BootstrapProviderConfigRequest struct {
	Config    ProviderConfig
	AppSecret string
	UpdatedBy string
}

// ExternalIdentity, LoginIssuer and KnowledgeImporter are narrow integration
// seams.  identity and projectknowledge can evolve independently while this
// module remains testable with local adapters.
type ExternalIdentity struct {
	Provider           string
	ExternalTenantID   string
	Issuer             string
	Subject, UnionID   string
	Email, DisplayName string
	Groups             []string
}

type LoginIssuer interface {
	IssueExternalLogin(context.Context, ExternalIdentity) (LoginOutcome, error)
}

type LoginPolicy struct {
	OrganizationID   string
	ConnectionID     string
	ExternalTenantID string
	AutoProvision    bool
}

// PolicyLoginIssuer is an optional deeper seam used by dynamic provider
// configurations. Existing LoginIssuer adapters remain source-compatible.
type PolicyLoginIssuer interface {
	IssueExternalLoginWithPolicy(context.Context, ExternalIdentity, LoginPolicy) (LoginOutcome, error)
}

type LinkIdentityPolicy struct {
	OrganizationID   string
	ConnectionID     string
	ExternalTenantID string
	UserID           string
}

// ExternalIdentityLinker 将已验证的外部主体绑定到已认证的既有平台用户。
type ExternalIdentityLinker interface {
	LinkExternalIdentity(context.Context, ExternalIdentity, LinkIdentityPolicy) error
}

type ImportExternalDocumentRequest struct {
	ProjectID        string
	WorkspaceID      string
	ActorID          string
	IsWorkspaceAdmin bool
	Tenant           string
	Path             string
	Source           ExternalDocumentRef
	Title            string
	Markdown         string
	SHA256           string
}

type ImportExternalDocumentResult struct {
	Status   SyncStatus
	PageID   string
	Revision uint64
}

type KnowledgeImporter interface {
	ImportExternalDocument(context.Context, ImportExternalDocumentRequest) (ImportExternalDocumentResult, error)
}

type ArchiveExternalDocumentRequest struct {
	WorkspaceID, ProjectID, ActorID, Provider, ExternalDocumentID string
}

type KnowledgeArchiver interface {
	ArchiveExternalDocument(context.Context, ArchiveExternalDocumentRequest) error
}

type IdentityBindingGuard interface {
	CanUseOrganization(context.Context, string) error
	CanSwitchProvider(context.Context, string, string, string) error
}

// SecretCipher encrypts OAuth verifier and content-token envelopes at rest.
// Its AAD is supplied by the Service and binds ciphertext to its record.
type SecretCipher interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}

type (
	TokenEnvelope            = tokenEnvelope
	ProviderConfigRecord     = providerConfigRecord
	AuthorizationTransaction = authorizationTransaction
	ConnectionCredential     = connectionCredential
)

type tokenEnvelope struct {
	KeyVersion string
	Ciphertext string
}

type providerConfigRecord struct {
	Config         ProviderConfig
	Secret         tokenEnvelope
	SecretRevision uint64
}

type authorizationTransaction struct {
	ID               string
	OrganizationID   string
	Purpose          Purpose
	Provider         string
	ProviderRevision uint64
	StateHash        []byte
	Verifier         tokenEnvelope
	Nonce            string
	OwnerUserID      string
	WorkspaceID      string
	BrowserProofHash []byte
	ReturnTo         string
	RedirectURI      string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	ConsumedAt       *time.Time
}

type grantedCredential struct {
	AccessToken           string
	RefreshToken          string
	ExpiresAt             *time.Time
	RefreshTokenExpiresAt *time.Time
	CredentialGeneration  uint64
	Scopes                []string
	TenantID              string
	Subject               string
}

type connectionCredential struct {
	// ObservedAt 只在 PG 读取时填充，不持久化也不对外输出。
	ObservedAt            time.Time
	ConnectionID          string
	Token                 tokenEnvelope
	ExpiresAt             *time.Time
	RefreshTokenExpiresAt *time.Time
	Generation            uint64
	RefreshState          credentialRefreshPhase
	RefreshLeaseID        string
	RefreshDeadline       *time.Time
	RefreshRetryAt        *time.Time
}

type fetchedDocument struct {
	Ref      ExternalDocumentRef
	Title    string
	Markdown string
}

// Provider is a private seam for true external SaaS implementations.  The
// public Service never exposes it to Console callers.
type Provider interface {
	ID() string
	AuthorizationURL(context.Context, AuthorizationRequest) (string, error)
	ExchangeLogin(context.Context, string, string, string) (ExternalIdentity, error)
	ExchangeContentGrant(context.Context, string, string) (grantedCredential, error)
	RefreshContentGrant(context.Context, string) (grantedCredential, error)
	FetchDocument(context.Context, grantedCredential, string) (fetchedDocument, error)
}

type AuthorizationRequest struct {
	Purpose       Purpose
	State         string
	Nonce         string
	CodeChallenge string
	RedirectURI   string
}

type Repository interface {
	CreateAuthorization(context.Context, authorizationTransaction) error
	ConsumeAuthorization(context.Context, []byte, time.Time) (authorizationTransaction, error)
	SaveConnection(context.Context, ContentConnection, connectionCredential) error
	UpdateCredential(context.Context, string, connectionCredential, time.Time) error
	TryClaimCredentialRefresh(context.Context, credentialRefreshClaim) (bool, error)
	FinishCredentialRefresh(context.Context, credentialRefreshClaim, credentialRefreshResult, time.Time) error
	GetConnection(context.Context, string) (ContentConnection, connectionCredential, error)
	ListConnections(context.Context, string, string) ([]ContentConnection, error)
	RevokeConnection(context.Context, string, time.Time) error
	RecordSyncRun(context.Context, SyncRun) error
	ListProviderConfigs(context.Context, string) ([]providerConfigRecord, error)
	GetProviderConfig(context.Context, string, string) (providerConfigRecord, error)
	SaveProviderConfig(context.Context, providerConfigRecord, *tokenEnvelope, uint64) (providerConfigRecord, error)
	GetOrganizationIMPolicy(context.Context, string) (OrganizationIMPolicy, error)
	SaveOrganizationIMPolicy(context.Context, OrganizationIMPolicy, uint64) (OrganizationIMPolicy, error)
	// GetOrganizationIMSnapshot 在一致的读视图内返回策略、被激活的提供方配置与
	// 接入代次；不存在的部分保持零值。
	GetOrganizationIMSnapshot(context.Context, string) (OrganizationIMSnapshot, error)
}

// OrganizationIMSnapshot 是组织 IM 权威的一致读取结果。Generation 的写入发生在
// SaveProviderConfig / SaveOrganizationIMPolicy 的同一事务或同一锁内，所以快照中
// 的代次一定对应其中的策略与配置。
type OrganizationIMSnapshot struct {
	Policy       *OrganizationIMPolicy
	ActiveConfig *providerConfigRecord
	Generation   uint64
}
