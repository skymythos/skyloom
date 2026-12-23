// Package gitconnector separates deployment-global Git service definitions
// from per-user access tokens.
package gitconnector

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

var (
	ErrInvalid            = errors.New("invalid Git connector")
	ErrForbidden          = errors.New("Git connector operation is forbidden")
	ErrNotFound           = errors.New("Git connector not found")
	ErrRevisionConflict   = errors.New("Git connector revision conflict")
	ErrSecretUnavailable  = errors.New("Git credential is unavailable")
	ErrRemoteUnauthorized = errors.New("Git credential was rejected by the remote service")
	ErrRemoteUnavailable  = errors.New("Git remote service is unavailable")
	idPattern             = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	gitRevisionPattern    = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

type Provider string
const (
	ProviderGitHub Provider = "github"
	ProviderGitLab Provider = "gitlab"
)

type Connector struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Provider   Provider `json:"provider"`
	BaseURL    string   `json:"baseUrl"`
	APIBaseURL string   `json:"apiBaseUrl"`
	Enabled    bool     `json:"enabled"`
	Revision   uint64   `json:"revision"`
}

type AvailableConnector struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Provider   Provider `json:"provider"`
	BaseURL    string   `json:"baseUrl"`
	APIBaseURL string   `json:"apiBaseUrl"`
	Enabled    bool     `json:"enabled"`
	Revision   uint64   `json:"revision"`
}

// EventSource 是事件触发器选择器可读的 Connector 安全投影：只含标识、名称、
// provider 与启用状态，不含地址、凭据或 revision。
type EventSource struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider Provider `json:"provider"`
	Enabled  bool     `json:"enabled"`
}

type SaveRequest struct {
	Connector        Connector `json:"connector"`
	ExpectedRevision uint64    `json:"expectedRevision"`
}

type CredentialStatus struct {
	NeedsReauthorization bool       `json:"needsReauthorization,omitempty"`
	ConnectorID          string     `json:"connectorId"`
	Configured           bool       `json:"configured"`
	Revision             uint64     `json:"revision"`
	UpdatedAt            *time.Time `json:"updatedAt,omitempty"`
	AuthorizationType    string     `json:"authorizationType,omitempty"`
	ExpiresAt            *time.Time `json:"expiresAt,omitempty"`
}

type SetCredentialRequest struct {
	ConnectorID      string `json:"connectorId"`
	Token            string `json:"token"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type DeleteCredentialRequest struct {
	ConnectorID      string `json:"connectorId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// Selection is safe to persist on a Task. It contains no token.
type Selection struct {
	ConnectorID         string   `json:"connectorId"`
	ConnectorRevision   uint64   `json:"connectorRevision"`
	CredentialRevision  uint64   `json:"credentialRevision"`
	Provider            Provider `json:"provider"`
	RepositoryAuthority string   `json:"repositoryAuthority"`
}

type ResolvedCredential struct {
	Selection
	BaseURL    string `json:"-"`
	APIBaseURL string `json:"-"`
	RawBaseURL string `json:"-"`
	Secret     string `json:"-"`
	Anonymous  bool   `json:"-"`
}

type EncryptedCredential = encryptedCredential

type encryptedCredential struct {
	UserID, ConnectorID, Ciphertext, WrappedDEK, KeyVersion string
	AuthorizationType                                       string
	ExpiresAt                                               *time.Time
	Configured                                              bool
	Revision                                                uint64
	UpdatedAt                                               time.Time
}

type Repository interface {
	GetWorkspaceCredential(context.Context, string, string, uint64) (encryptedWorkspaceCredential, error)
	SaveWorkspaceCredential(context.Context, encryptedWorkspaceCredential, uint64) (encryptedWorkspaceCredential, error)
	ListConnectors(context.Context) ([]Connector, error)
	GetConnector(context.Context, string) (Connector, error)
	SaveConnector(context.Context, Connector, uint64) (Connector, error)
	ListCredentials(context.Context, string) ([]encryptedCredential, error)
	GetCredential(context.Context, string, string, uint64) (encryptedCredential, error)
	SaveCredential(context.Context, encryptedCredential, uint64) (encryptedCredential, error)
	DeleteCredential(context.Context, string, string, uint64, time.Time) (encryptedCredential, error)
}

type Registry struct {
	repository              Repository
	keys                    llmgateway.KeyProvider
	httpClient              HTTPClient
	now                     func() time.Time
	authority               CredentialAuthority
	allowAnonymousPublicGit bool
	oauthSettings           OAuthSettings
	oauthRefreshFailed      sync.Map
}

type ServiceOption func(*Registry)
func WithHTTPClient(client HTTPClient) ServiceOption {
	return func(registry *Registry) {
		if client != nil {
			registry.httpClient = client
		}
	}
}

// WithAnonymousPublicRepositories permits task preflight to fall back to
// unauthenticated provider requests when the current user has no Git
// credential. Private repositories still fail closed at the provider.
func WithAnonymousPublicRepositories() ServiceOption {
	return func(registry *Registry) { registry.allowAnonymousPublicGit = true }
}

func NewService(repository Repository, keys llmgateway.KeyProvider, options ...ServiceOption) *Registry {
	registry := &Registry{repository: repository, keys: keys, httpClient: defaultResilientHTTPClient(), now: time.Now}
	for _, option := range options {
		option(registry)
	}
	return registry
}

// Bootstrap ensures a deployment-global connector exists without overwriting
// an administrator-managed revision.
func (r *Registry) Bootstrap(ctx context.Context, connector Connector) error {
	if _, err := r.repository.GetConnector(ctx, connector.ID); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	canonical, err := canonicalConnector(connector)
	if err != nil {
		return err
	}
	_, err = r.repository.SaveConnector(ctx, canonical, 0)
	if errors.Is(err, ErrRevisionConflict) {
		return nil
	}
	return err
}

func (r *Registry) Save(ctx context.Context, request SaveRequest) (Connector, error) {
	if err := requireAdmin(ctx); err != nil {
		return Connector{}, err
	}
	connector, err := canonicalConnector(request.Connector)
	if err != nil {
		return Connector{}, err
	}
	return r.repository.SaveConnector(ctx, connector, request.ExpectedRevision)
}

func (r *Registry) ListAdmin(ctx context.Context) ([]Connector, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	return r.repository.ListConnectors(ctx)
}

func (r *Registry) ListAvailable(ctx context.Context) ([]AvailableConnector, error) {
	if _, err := currentUser(ctx); err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AvailableConnector, 0, len(connectors))
	for _, connector := range connectors {
		if connector.Enabled {
			out = append(out, AvailableConnector(connector))
		}
	}
	return out, nil
}

// DescribeEnabled 报告部署级 Connector 的 provider 和启用状态，供 Control Plane
// 内部的 Connector 事件入口解析使用。
//
// 原因：事件入口在验签前需要知道 provider 才能派生签名密钥，但 Connector 定义是
// 部署级配置，不是当前用户资源，因此这里不做 principal 检查；它只返回 provider 与
// enabled，不返回凭据、仓库地址或 revision，所以不能用于读取敏感配置。
// 输入：connectorID；不合法的 ID 与不存在的 Connector 都返回 ("", false, nil)，
// 让入口把“未知”和“禁用”统一按不可用处理，不向投递方区分存在性。
// 输出：provider、enabled 与仓储错误；不修改任何状态。
// input → output：
//
//	("github-com") → (ProviderGitHub, true, nil)
//	("missing") → ("", false, nil)
//	("invalid id") → ("", false, nil)
func (r *Registry) DescribeEnabled(ctx context.Context, connectorID string) (Provider, bool, error) {
	if r == nil || !idPattern.MatchString(connectorID) {
		return "", false, nil
	}
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return connector.Provider, connector.Enabled, nil
}

// ListEventSources 返回全部部署级 Git Connector（含 disabled）的安全投影，
// 供事件触发器选择器解释每个来源为何可用或不可用。
//
// 与 ListAvailable 不同，它不隐藏禁用项；与 ListAdmin 不同，它不要求管理员，
// 也不返回 BaseURL/APIBaseURL。调用方仍然必须是已认证用户，并且由 transport
// 层校验目标工作区的访问权限。
// 输入：无；输出：按 ID 排序的安全投影，可能为空。
// 边界：仓储错误原样返回，由调用方映射为 503；不修改任何状态。
func (r *Registry) ListEventSources(ctx context.Context) ([]EventSource, error) {
	if r == nil {
		return nil, nil
	}
	if _, err := currentUser(ctx); err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EventSource, 0, len(connectors))
	for _, connector := range connectors {
		out = append(out, EventSource{ID: connector.ID, Name: connector.Name, Provider: connector.Provider, Enabled: connector.Enabled})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *Registry) SetCurrent(ctx context.Context, request SetCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || request.Token == "" || strings.TrimSpace(request.Token) != request.Token || len(request.Token) > 16<<10 {
		return CredentialStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, request.ConnectorID)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !connector.Enabled {
		return CredentialStatus{}, ErrNotFound
	}
	revision := request.ExpectedRevision + 1
	ciphertext, wrapped, err := r.encryptBound(ctx, connector, request.Token, credentialAAD(userID, request.ConnectorID, revision))
	if err != nil {
		return CredentialStatus{}, err
	}
	saved, err := r.repository.SaveCredential(ctx, encryptedCredential{UserID: userID, ConnectorID: request.ConnectorID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: revision, UpdatedAt: r.now().UTC()}, request.ExpectedRevision)
	if err != nil {
		return CredentialStatus{}, err
	}
	return credentialStatus(saved), nil
}

func (r *Registry) StatusCurrent(ctx context.Context, connectorID string) ([]CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	if connectorID != "" && !idPattern.MatchString(connectorID) {
		return nil, ErrInvalid
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]encryptedCredential, len(credentials))
	for _, credential := range credentials {
		byID[credential.ConnectorID] = credential
	}
	values := make([]CredentialStatus, 0, len(connectors))
	for _, connector := range connectors {
		if !connector.Enabled || connectorID != "" && connector.ID != connectorID {
			continue
		}
		if credential, ok := byID[connector.ID]; ok {
			value := credentialStatus(credential)
			value.NeedsReauthorization = credential.Configured && (!bindingMatches(connector, credential.Ciphertext) || credential.AuthorizationType == "oauth" && !r.oauthCredentialConfigCurrent(ctx, connector, credential))
			value.Configured = value.Configured && !value.NeedsReauthorization
			values = append(values, value)
		} else {
			values = append(values, CredentialStatus{ConnectorID: connector.ID})
		}
	}
	if connectorID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

func (r *Registry) DeleteCurrent(ctx context.Context, request DeleteCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || request.ExpectedRevision == 0 {
		return CredentialStatus{}, ErrInvalid
	}
	saved, err := r.repository.DeleteCredential(ctx, userID, request.ConnectorID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return CredentialStatus{}, err
	}
	return credentialStatus(saved), nil
}

func (r *Registry) ResolveForTask(ctx context.Context, userID, repositoryURL string, frozen *Selection) (ResolvedCredential, error) {
	return r.resolveUserCredential(ctx, userID, repositoryURL, frozen, false, false, true)
}

// ResolveForClone resolves only the authenticated user's credential. HTTP is
// accepted because the clone contract permits it; platform credentials are
// deliberately unavailable through this path.
func (r *Registry) ResolveForClone(ctx context.Context, userID, repositoryURL string, connectorID string) (ResolvedCredential, error) {
	var selection *Selection
	if connectorID != "" {
		if !idPattern.MatchString(connectorID) {
			return ResolvedCredential{}, ErrInvalid
		}
		selection = &Selection{ConnectorID: connectorID}
	}
	return r.resolveUserCredential(ctx, userID, repositoryURL, selection, true, connectorID == "", false)
}

func (r *Registry) resolveUserCredential(ctx context.Context, userID, repositoryURL string, frozen *Selection, allowHTTP, anonymousWhenMissing, configuredAnonymousPolicy bool) (ResolvedCredential, error) {
	parsed, err := url.Parse(repositoryURL)
	if err != nil || parsed == nil {
		return ResolvedCredential{}, ErrInvalid
	}
	validScheme := parsed.Scheme == "https" || allowHTTP && parsed.Scheme == "http"
	if userID == "" || !validScheme || parsed.Host == "" || parsed.User != nil {
		return ResolvedCredential{}, ErrInvalid
	}
	authority := canonicalAuthority(parsed)
	selected, err := r.selectUserConnector(ctx, userID, parsed, frozen, allowHTTP)
	if err != nil {
		return ResolvedCredential{}, err
	}
	// A ConnectorID-only selection is an editable creation hint. Once a
	// positive revision is frozen, recovery must remain revision-exact.
	if frozen != nil && frozen.ConnectorRevision > 0 && (frozen.ConnectorRevision != selected.Revision || frozen.RepositoryAuthority != authority) {
		return ResolvedCredential{}, ErrRevisionConflict
	}
	credentialRevision := uint64(0)
	if frozen != nil {
		credentialRevision = frozen.CredentialRevision
	}
	credential, err := r.repository.GetCredential(ctx, userID, selected.ID, credentialRevision)
	missingCredential := errors.Is(err, ErrNotFound) || err == nil && !credential.Configured
	if missingCredential && anonymousWhenMissing && credentialRevision == 0 {
		selection := Selection{ConnectorID: selected.ID, ConnectorRevision: selected.Revision, Provider: selected.Provider, RepositoryAuthority: authority}
		return ResolvedCredential{Selection: selection, BaseURL: selected.BaseURL, APIBaseURL: selected.APIBaseURL, RawBaseURL: "https://raw.githubusercontent.com", Anonymous: true}, nil
	}
	if (err != nil || !credential.Configured) && configuredAnonymousPolicy && r.allowAnonymousPublicGit && credentialRevision == 0 {
		selection := Selection{ConnectorID: selected.ID, ConnectorRevision: selected.Revision, Provider: selected.Provider, RepositoryAuthority: authority}
		return ResolvedCredential{Selection: selection, BaseURL: selected.BaseURL, APIBaseURL: selected.APIBaseURL, RawBaseURL: "https://raw.githubusercontent.com", Anonymous: true}, nil
	}
	if err != nil || !credential.Configured {
		return ResolvedCredential{}, ErrSecretUnavailable
	}
	secret, err := r.personalCredentialSecret(ctx, *selected, credential)
	if err != nil {
		return ResolvedCredential{}, err
	}
	selection := Selection{ConnectorID: selected.ID, ConnectorRevision: selected.Revision, CredentialRevision: credential.Revision, Provider: selected.Provider, RepositoryAuthority: authority}
	return ResolvedCredential{Selection: selection, BaseURL: selected.BaseURL, APIBaseURL: selected.APIBaseURL, Secret: string(secret)}, nil
}

// ResolveRevisionForTask uses the Registry's configured HTTP transport so
// enterprise Git CA and timeout policy remain identical to catalog access.
func (r *Registry) ResolveRevisionForTask(ctx context.Context, credential ResolvedCredential, repositoryURL, branch string) (string, error) {
	return ResolveRevision(ctx, credential, repositoryURL, branch, r.httpClient)
}

func (r *Registry) ReadFilesAtRevisionForTask(ctx context.Context, credential ResolvedCredential, repositoryURL, revision string, paths []string) (map[string][]byte, error) {
	return ReadFilesAtRevision(ctx, credential, repositoryURL, revision, paths, r.httpClient)
}

func canonicalConnector(value Connector) (Connector, error) {
	if !idPattern.MatchString(value.ID) || strings.TrimSpace(value.Name) != value.Name || value.Name == "" || len(value.Name) > 128 || value.Provider != ProviderGitHub && value.Provider != ProviderGitLab {
		return Connector{}, ErrInvalid
	}
	baseURL, err := canonicalHTTPSURL(value.BaseURL)
	if err != nil {
		return Connector{}, err
	}
	apiURL, err := connectorAPIURL(value.Provider, baseURL, value.APIBaseURL)
	if err != nil {
		return Connector{}, err
	}
	if canonicalAuthority(baseURL) != canonicalAuthority(apiURL) && value.Provider == ProviderGitLab {
		return Connector{}, ErrInvalid
	}
	value.BaseURL, value.APIBaseURL = strings.TrimRight(baseURL.String(), "/"), strings.TrimRight(apiURL.String(), "/")
	return value, nil
}

func canonicalHTTPSURL(value string) (*url.URL, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return nil, ErrInvalid
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, ErrInvalid
	}
	parsed.Host = strings.ToLower(parsed.Host)
	return parsed, nil
}

func canonicalAuthority(parsed *url.URL) string {
	if parsed.Port() != "" {
		return strings.ToLower(parsed.Host)
	}
	return net.JoinHostPort(strings.ToLower(parsed.Hostname()), "443")
}

func currentUser(ctx context.Context) (string, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" {
		return "", ErrForbidden
	}
	return principal.SubjectID, nil
}
func requireAdmin(ctx context.Context) error {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.HasRole(identity.RoleSystemAdmin) {
		return ErrForbidden
	}
	return nil
}
func credentialStatus(value encryptedCredential) CredentialStatus {
	updated := value.UpdatedAt
	return CredentialStatus{ConnectorID: value.ConnectorID, Configured: value.Configured, Revision: value.Revision, UpdatedAt: &updated, AuthorizationType: value.AuthorizationType, ExpiresAt: value.ExpiresAt}
}

func credentialAAD(userID, connectorID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("%s\x00%s\x00%d", userID, connectorID, revision))
}

func seal(key, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, plaintext, aad)), nil
}
func open(key []byte, encoded string, aad []byte) ([]byte, error) {
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(sealed) < aead.NonceSize() {
		return nil, ErrInvalid
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], aad)
}
