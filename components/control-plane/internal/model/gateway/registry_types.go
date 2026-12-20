package llmgateway

import (
	"context"
	"errors"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
	"regexp"
	"time"
)

var (
	ErrInvalid                  = errors.New("invalid LLM gateway")
	ErrForbidden                = errors.New("LLM gateway operation is forbidden")
	ErrNotFound                 = errors.New("LLM gateway not found")
	ErrRevisionConflict         = errors.New("LLM gateway revision conflict")
	ErrGatewayAlreadyConfigured = errors.New("LLM gateway is already configured")
	ErrGatewayInUse             = errors.New("LLM gateway has models or active default references")
	ErrGatewayDisabled          = errors.New("LLM gateway is disabled")
	ErrSecretUnavailable        = errors.New("LLM gateway credential is unavailable")
	ErrDiscoveryUnauthorized    = errors.New("LLM gateway model discovery unauthorized")
	ErrDiscoveryFailed          = errors.New("LLM gateway model discovery failed")
	ErrEmbeddingProbeFailed     = errors.New("embedding gateway probe failed")
	idPattern                   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	providerPattern             = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)
	modelIDPattern              = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$`)
	modelNamePattern            = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,62}$`)
)

type Model struct {
	ProviderID          string                   `json:"providerId"`
	ModelID             string                   `json:"modelId"`
	IconBrand           string                   `json:"iconBrand,omitempty"`
	Protocol            runnerv1.ModelProtocol   `json:"protocol,omitempty"`
	SupportedProtocols  []runnerv1.ModelProtocol `json:"supportedProtocols,omitempty"`
	PreferredRuntimeID  string                   `json:"preferredRuntimeId,omitempty"`
	DefaultRuntimeID    string                   `json:"defaultRuntimeId,omitempty"`
	BaseURL             string                   `json:"baseUrl,omitempty"`
	EmbeddingDimension  int                      `json:"embeddingDimension,omitempty"`
	ContextWindowTokens int                      `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int                      `json:"maxOutputTokens,omitempty"`
	InputModalities     []string                 `json:"inputModalities,omitempty"`
	Pricing             llmcost.Prices           `json:"pricing,omitzero"`
}

type GatewayKind string

const (
	GatewayKindLLM              GatewayKind = "llm"
	GatewayKindEmbedding        GatewayKind = "embedding"
	GatewayKindPersonalProvider GatewayKind = "personal-provider"
)

type GatewaySource string

const (
	GatewaySourceBuiltin GatewaySource = "builtin"
	GatewaySourceCustom  GatewaySource = "custom"
)

type Gateway struct {
	Deleted         bool                     `json:"-"`
	Enabled         *bool                    `json:"enabled,omitempty"`
	Source          GatewaySource            `json:"source"`
	SourceGatewayID string                   `json:"sourceGatewayId,omitempty"`
	ID              string                   `json:"id"`
	Kind            GatewayKind              `json:"kind"`
	Name            string                   `json:"name"`
	BaseURL         string                   `json:"baseUrl"`
	CatalogType     string                   `json:"catalogType,omitempty"`
	Protocols       []runnerv1.ModelProtocol `json:"protocols"`
	Models          map[string]Model         `json:"models"`
	Revision        uint64                   `json:"revision"`
}
type AvailableGateway struct {
	ID        string                   `json:"id"`
	Name      string                   `json:"name"`
	Protocols []runnerv1.ModelProtocol `json:"protocols"`
	Models    map[string]Model         `json:"models"`
	Revision  uint64                   `json:"revision"`
	// BaseURL 是凭据所属网关的地址；模型 BaseURL 表示单模型端点覆盖，两者语义不同。
	BaseURL string `json:"baseUrl"`
}
type ModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}
type ResolvedModel struct {
	GatewayID           string                   `json:"gatewayId"`
	GatewayRevision     uint64                   `json:"gatewayRevision"`
	CredentialRevision  uint64                   `json:"credentialRevision"`
	Model               string                   `json:"model"`
	ProviderID          string                   `json:"providerId"`
	ModelID             string                   `json:"modelId"`
	PreferredRuntimeID  string                   `json:"preferredRuntimeId,omitempty"`
	DefaultRuntimeID    string                   `json:"defaultRuntimeId,omitempty"`
	ContextWindowTokens int                      `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int                      `json:"maxOutputTokens,omitempty"`
	InputModalities     []string                 `json:"inputModalities,omitempty"`
	Protocol            runnerv1.ModelProtocol   `json:"protocol"`
	SupportedProtocols  []runnerv1.ModelProtocol `json:"supportedProtocols,omitempty"`
	Pricing             llmcost.Snapshot         `json:"pricing"`
	BaseURL             string                   `json:"-"`
	// RawBaseURL 保留模型原始端点，供 CLI 按最终选择的协议生成运行时地址。
	RawBaseURL       string           `json:"-"`
	Secret           string           `json:"-"`
	CredentialSource CredentialSource `json:"credentialSource"`
}

type CredentialSource string

const (
	CredentialSourceUnknown   CredentialSource = "unknown"
	CredentialSourcePlatform  CredentialSource = "platform"
	CredentialSourceWorkspace CredentialSource = "workspace"
	CredentialSourceUser      CredentialSource = "user"
)

type SaveRequest struct {
	Gateway          Gateway `json:"gateway"`
	ExpectedRevision uint64  `json:"expectedRevision"`
}
type CredentialStatus struct {
	GatewayID            string           `json:"gatewayId"`
	Source               CredentialSource `json:"source,omitempty"`
	NeedsReauthorization bool             `json:"needsReauthorization,omitempty"`
	Configured           bool             `json:"configured"`
	Revision             uint64           `json:"revision"`
	UpdatedAt            *time.Time       `json:"updatedAt,omitempty"`
}
type SetCredentialRequest struct {
	GatewayID        string `json:"gatewayId"`
	APIKey           string `json:"apiKey"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type DeleteCredentialRequest struct {
	GatewayID        string `json:"gatewayId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// PlatformCredentialStatus is safe for administrator RPC responses. Secret
// material is never part of this projection.
type PlatformCredentialStatus struct {
	AuthMode             string     `json:"authMode,omitempty"`
	HeaderKey            string     `json:"headerKey,omitempty"`
	GatewayID            string     `json:"gatewayId"`
	NeedsReauthorization bool       `json:"needsReauthorization,omitempty"`
	Configured           bool       `json:"configured"`
	Revision             uint64     `json:"revision"`
	UpdatedAt            *time.Time `json:"updatedAt,omitempty"`
}
type SetPlatformCredentialRequest struct {
	HeaderKey        string `json:"headerKey,omitempty"`
	HeaderValue      string `json:"headerValue,omitempty"`
	GatewayID        string `json:"gatewayId"`
	APIKey           string `json:"apiKey"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type DeletePlatformCredentialRequest struct {
	GatewayID        string `json:"gatewayId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// WorkspaceCredentialStatus 返回 Fusion Agents 的工作区凭据状态，不返回密钥。
// 未配置时 Source 为 unknown；员工个人执行和平台服务不会使用这个凭据。
type WorkspaceCredentialStatus struct {
	WorkspaceID          string           `json:"workspaceId"`
	GatewayID            string           `json:"gatewayId"`
	NeedsReauthorization bool             `json:"needsReauthorization,omitempty"`
	Configured           bool             `json:"configured"`
	Source               CredentialSource `json:"source"`
	Revision             uint64           `json:"revision"`
	UpdatedAt            *time.Time       `json:"updatedAt,omitempty"`
}
type SetWorkspaceCredentialRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	GatewayID        string `json:"gatewayId"`
	APIKey           string `json:"apiKey"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type DeleteWorkspaceCredentialRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	GatewayID        string `json:"gatewayId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type DiscoverModelsRequest struct {
	HeaderKey       string `json:"headerKey,omitempty"`
	HeaderValue     string `json:"headerValue,omitempty"`
	GatewayID       string `json:"gatewayId,omitempty"`
	SourceGatewayID string `json:"sourceGatewayId,omitempty"`
	BaseURL         string `json:"baseUrl"`
	APIKey          string `json:"apiKey,omitempty"`
	IncludeMetadata bool   `json:"includeMetadata,omitempty"`
	CatalogType     string `json:"catalogType,omitempty"`
}
type ProbeEmbeddingRequest struct {
	HeaderKey       string `json:"headerKey,omitempty"`
	HeaderValue     string `json:"headerValue,omitempty"`
	GatewayID       string `json:"gatewayId,omitempty"`
	SourceGatewayID string `json:"sourceGatewayId,omitempty"`
	BaseURL         string `json:"baseUrl"`
	APIKey          string `json:"apiKey,omitempty"`
	ModelID         string `json:"modelId"`
}
type EmbeddingProbeResult struct {
	ModelID   string `json:"modelId"`
	Dimension int    `json:"dimension"`
}

// PlatformAgentModelSelection is the single model used by the platform Chat
// Agent. It is deployment-scoped and deliberately has no Workspace identity.
type PlatformAgentModelSelection struct {
	GatewayID string    `json:"gatewayId"`
	Model     string    `json:"model"`
	Revision  uint64    `json:"revision"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type SelectPlatformAgentModelRequest struct {
	GatewayID        string `json:"gatewayId"`
	Model            string `json:"model"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// DeveloperAgentCLIProfile binds one registered Developer Agent CLI to a
// platform-managed model and credential. It deliberately has no Workspace
// identity: Workspaces control access, while this configuration is platform
// governance.
type DeveloperAgentCLIProfile struct {
	CLIID              string                   `json:"cliId"`
	DisplayName        string                   `json:"displayName,omitempty"`
	SupportedProtocols []runnerv1.ModelProtocol `json:"supportedProtocols,omitempty"`
	Enabled            bool                     `json:"enabled"`
	GatewayID          string                   `json:"gatewayId,omitempty"`
	Model              string                   `json:"model,omitempty"`
	Revision           uint64                   `json:"revision"`
	Status             string                   `json:"status,omitempty"`
	StatusCode         string                   `json:"statusCode,omitempty"`
	UpdatedBy          string                   `json:"updatedBy,omitempty"`
	UpdatedAt          time.Time                `json:"updatedAt,omitzero"`

	RequiresTokenCapacities bool `json:"requiresTokenCapacities"`
}

type ConfigureDeveloperAgentCLIProfileRequest struct {
	CLIID            string `json:"cliId"`
	Enabled          bool   `json:"enabled"`
	GatewayID        string `json:"gatewayId"`
	Model            string `json:"model"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type encryptedCredential struct {
	UserID, GatewayID, Ciphertext, WrappedDEK, KeyVersion string
	Configured                                            bool
	Revision                                              uint64
	UpdatedAt                                             time.Time
}
type encryptedPlatformCredential struct {
	AuthMode, HeaderKey                           string
	GatewayID, Ciphertext, WrappedDEK, KeyVersion string
	Configured                                    bool
	Revision                                      uint64
	UpdatedAt                                     time.Time
}
type encryptedWorkspaceCredential struct {
	WorkspaceID, GatewayID, Ciphertext, WrappedDEK, KeyVersion string
	Configured                                                 bool
	Revision                                                   uint64
	UpdatedAt                                                  time.Time
}

type Repository interface {
	ListGateways(context.Context) ([]Gateway, error)
	GetGateway(context.Context, string) (Gateway, error)
	SaveGateway(context.Context, Gateway, uint64) (Gateway, error)
	DeleteGateway(context.Context, string, uint64) error
	ListCredentials(context.Context, string) ([]encryptedCredential, error)
	GetCredential(context.Context, string, string) (encryptedCredential, error)
	GetCredentialRevision(context.Context, string, string, uint64) (encryptedCredential, error)
	SaveCredential(context.Context, encryptedCredential, uint64) (encryptedCredential, error)
	DeleteCredential(context.Context, string, string, uint64, time.Time) (encryptedCredential, error)
	ListPlatformCredentials(context.Context) ([]encryptedPlatformCredential, error)
	GetPlatformCredential(context.Context, string, uint64) (encryptedPlatformCredential, error)
	SavePlatformCredential(context.Context, encryptedPlatformCredential, uint64) (encryptedPlatformCredential, error)
	DeletePlatformCredential(context.Context, string, uint64, time.Time) (encryptedPlatformCredential, error)
	ListWorkspaceCredentials(context.Context, string) ([]encryptedWorkspaceCredential, error)
	GetWorkspaceCredential(context.Context, string, string, uint64) (encryptedWorkspaceCredential, error)
	SaveWorkspaceCredential(context.Context, encryptedWorkspaceCredential, uint64) (encryptedWorkspaceCredential, error)
	DeleteWorkspaceCredential(context.Context, string, string, uint64, time.Time) (encryptedWorkspaceCredential, error)
	GetPlatformAgentModel(context.Context) (PlatformAgentModelSelection, error)
	SavePlatformAgentModel(context.Context, PlatformAgentModelSelection, uint64) (PlatformAgentModelSelection, error)
	ListDeveloperAgentCLIProfiles(context.Context) ([]DeveloperAgentCLIProfile, error)
	SaveDeveloperAgentCLIProfile(context.Context, DeveloperAgentCLIProfile, uint64) (DeveloperAgentCLIProfile, error)
}

type KeyProvider interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}

// AESKeyProvider 封装多版本本地 AES-256-GCM 主密钥提供方，保持历史密文可读并支持平滑轮换。
type AESKeyProvider struct {
	inner *secretstorage.LocalAESKeyProvider
}

// NewAESKeyProvider 使用单个初始版本与主密钥构造凭据密钥提供方。
func NewAESKeyProvider(version string, key []byte) (*AESKeyProvider, error) {
	return NewMultiVersionAESKeyProvider(version, map[string][]byte{version: key})
}

// NewMultiVersionAESKeyProvider 使用激活版本与完整版本密钥环构造支持无缝轮换的密钥提供方。
func NewMultiVersionAESKeyProvider(activeVersion string, rawKeys map[string][]byte) (*AESKeyProvider, error) {
	inner, err := secretstorage.NewLocalAESKeyProvider(activeVersion, rawKeys)
	if err != nil {
		return nil, ErrInvalid
	}
	return &AESKeyProvider{inner: inner}, nil
}

// Version 返回当前写入使用的主密钥版本号。
func (p *AESKeyProvider) Version() string { return p.inner.ActiveVersion() }

// RotateActive 注册新版本主密钥并切换激活写入版本，同时保留全部历史解密环。
func (p *AESKeyProvider) RotateActive(version string, key []byte) error {
	if err := p.inner.RotateActive(version, key); err != nil {
		return ErrInvalid
	}
	return nil
}

// SecretKeyProvider 返回底层统一的 secretstorage.KeyProvider 接口供 Tier 2 密钥库复用。
func (p *AESKeyProvider) SecretKeyProvider() secretstorage.KeyProvider { return p.inner }

// Wrap 使用当前激活版本主密钥和关联数据加密明文。
func (p *AESKeyProvider) Wrap(ctx context.Context, plaintext, aad []byte) (string, error) {
	_, encoded, err := p.inner.Wrap(ctx, plaintext, aad)
	return encoded, err
}

// Unwrap 按密文记录的版本号解密并校验关联数据。
func (p *AESKeyProvider) Unwrap(ctx context.Context, version, encoded string, aad []byte) ([]byte, error) {
	plain, err := p.inner.Unwrap(ctx, version, encoded, aad)
	if err != nil {
		if errors.Is(err, secretstorage.ErrKeyUnavailable) {
			return nil, ErrSecretUnavailable
		}
		return nil, err
	}
	return plain, nil
}

// validIconBrand 限定目录展示品牌；空值表示按模型信息自动识别。
func validIconBrand(brand string) bool {
	switch brand {
	case "", "openai", "claude", "gemini", "deepseek", "qwen", "kimi", "zai", "mistral", "grok", "minimax", "generic":
		return true
	default:
		return false
	}
}
