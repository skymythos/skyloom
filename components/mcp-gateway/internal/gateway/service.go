// Package gateway 执行已由 Fusion 授权的 MCP 绑定；上游凭据从不进入 Agent 配置。
package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

var (
	ErrInvalid       = errors.New("invalid gateway request")
	ErrForbidden     = errors.New("gateway operation forbidden")
	ErrAuthorization = errors.New("upstream authorization required")
	ErrUpstream      = errors.New("upstream unavailable")
)

type Config struct {
	Store           storage.Store
	ManagementToken string
	BuiltinURL      string
	LarkMCPURL      string
	SigningKey      []byte
	BaseURL         string
	PeerBaseURL     string
	PeerHTTPClient  *http.Client
	SkillsPolicy    *mcpskills.Policy
	Policy          mcpendpoint.Policy
	Client          *http.Client
	Now             func() time.Time
}

type Service struct {
	config Config
	oauth  *oauth.Manager
}
type connection struct {
	Binding              api.BindingRequest `json:"binding"`
	Enabled              bool               `json:"enabled"`
	AllowedTools         []string           `json:"allowedTools"`
	PersonalAllowedTools []string           `json:"personalAllowedTools"`
}

// New 创建独立执行层。BaseURL 必须是 Runner 可达地址，不包含上游密钥。
func New(config Config) (*Service, error) {
	if !validBaseURL(config.BaseURL) {
		return nil, ErrInvalid
	}
	if config.Store == nil || len(config.ManagementToken) < 32 || len(config.SigningKey) < 32 {
		return nil, ErrInvalid
	}
	if config.BuiltinURL != "" && !validBuiltinURL(config.BuiltinURL) {
		return nil, ErrInvalid
	}
	if config.LarkMCPURL != "" && !validLarkMCPURL(config.LarkMCPURL) {
		return nil, ErrInvalid
	}
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	if config.Client == nil {
		config.Client = HTTPClient(config.Policy)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	s := &Service{config: config}
	s.oauth = oauth.New(config.Store, config.Client, s.checkURL)
	return s, nil
}

func validBaseURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	return u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "http" || u.Scheme == "https") && (u.Path == "" || u.Path == "/")
}

// Prepare 把主体与发布版本绑定，凭据更新替换加密投影但保留管理员收窄策略。
// 同资产两个用户得到不同 connectionId，A 的 Gateway token 不能访问 B 的工具。
// 工具范围仅编码在本次返回的短期租约凭据中，不写入共享绑定或影响 OAuth 身份。
func (s *Service) Prepare(ctx context.Context, request api.BindingRequest) (api.Prepared, error) {
	if err := validateIdentity(request); err != nil {
		return api.Prepared{}, err
	}
	if request.Source.Auth.Type == api.AuthTypeEnterpriseConnector && !api.ValidLarkEnterpriseBindingPurpose(request.Purpose) {
		return api.Prepared{}, ErrInvalid
	}
	if (request.ScopedAllowedTools != nil && !validPersonalTools(request.ScopedAllowedTools)) || (request.ScopedDeniedTools != nil && !validPersonalTools(request.ScopedDeniedTools)) {
		return api.Prepared{}, ErrInvalid
	}
	scope := bindingLeaseScope(request)
	if scope.managed != nil && (!scope.managed.Valid() || !scope.matchesWorkspace(request.WorkspaceID)) {
		return api.Prepared{}, ErrInvalid
	}
	if scope.caller != nil && (!scope.caller.Valid() || !scope.matchesWorkspace(request.WorkspaceID)) {
		return api.Prepared{}, ErrInvalid
	}
	request.ScopedAllowedTools, request.ScopedDeniedTools, request.ManagedScope, request.CallerIdentity = nil, nil, nil, nil
	source, err := s.normalize(ctx, request.Source)
	if err != nil {
		return api.Prepared{}, err
	}
	request.Source = source
	id := bindingID(request)
	token, err := s.issueScoped(id, scope)
	if err != nil {
		return api.Prepared{}, err
	}
	err = s.update(ctx, id, func(c *connection) error {
		if c.Binding.AssetID != "" && !sameDefinition(c.Binding.Source, request.Source) {
			return storage.ErrConflict
		}
		if !credentialsCurrent(c.Binding.CredentialRevisions, request.CredentialRevisions) {
			return storage.ErrConflict
		}
		if err := s.revokeChangedOAuth(ctx, id, c.Binding, request.Source); err != nil {
			return err
		}
		c.Binding = request
		return nil
	}, true)
	if err != nil {
		return api.Prepared{}, err
	}
	status, err := s.authStatus(ctx, id, request)
	if err != nil {
		return api.Prepared{}, err
	}
	return api.Prepared{ConnectionID: id, URL: s.config.BaseURL + "/mcp/" + id, Headers: map[string]string{"Authorization": "Bearer " + token}, AuthStatus: status}, nil
}

func validateIdentity(r api.BindingRequest) error {
	for _, v := range []string{r.OwnerUserID, r.WorkspaceID, r.EnvironmentID, r.AssetID, r.Version} {
		if strings.TrimSpace(v) == "" || len(v) > 256 || strings.ContainsAny(v, "\x00\r\n") {
			return ErrInvalid
		}
	}
	if len(r.Purpose) > 256 || strings.ContainsAny(r.Purpose, "\x00\r\n") {
		return ErrInvalid
	}
	return validateCredentialRevisions(r.CredentialRevisions)
}

func bindingID(r api.BindingRequest) string {
	identity := []string{r.OwnerUserID, r.WorkspaceID, r.EnvironmentID, r.AssetID, r.Version}
	if r.Purpose != "" {
		identity = append(identity, r.Purpose)
	}
	if r.Version == "current" {
		// current 的每个已保存定义独立冻结；凭据轮换仍复用连接和撤权边界。
		definition, _ := json.Marshal(withoutSecrets(r.Source))
		identity = append(identity, string(definition))
	}
	raw, _ := json.Marshal(identity)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func (s *Service) load(ctx context.Context, id string) (connection, uint64, error) {
	r, err := s.config.Store.Get(ctx, "binding:"+id)
	if err != nil {
		return connection{}, 0, err
	}
	var c connection
	if json.Unmarshal(r.Value, &c) != nil {
		return c, 0, ErrUpstream
	}
	return c, r.Version, nil
}

func (s *Service) update(ctx context.Context, id string, change func(*connection) error, create bool) error {
	for range 4 {
		c, revision, err := s.load(ctx, id)
		if errors.Is(err, storage.ErrNotFound) && create {
			c = connection{Enabled: true}
			err = nil
		}
		if err != nil {
			return err
		}
		if err := change(&c); err != nil {
			return err
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		err = s.config.Store.Put(ctx, "binding:"+id, raw, revision)
		if !errors.Is(err, storage.ErrConflict) {
			return err
		}
	}
	return storage.ErrConflict
}

func (s *Service) checkURL(value string) error { _, err := s.config.Policy.Check(value); return err }
func (s *Service) authStatus(ctx context.Context, id string, binding api.BindingRequest) (string, error) {
	if isGroupCollabSource(binding.Source) || isEnterpriseIMSource(binding.Source) {
		if s.config.BuiltinURL == "" {
			return "", ErrUpstream
		}
		return "not_required", nil
	}
	if binding.Source.Auth.Type == api.AuthTypeEnterpriseConnector {
		return larkAuthStatus(ctx, s.config, binding)
	}
	if binding.Source.Auth.Type != "oauth" {
		return "not_required", nil
	}
	sharedID, err := s.oauth.BindingID(ctx, id, binding)
	if err != nil {
		return "", err
	}
	return s.oauth.StatusForSource(ctx, sharedID, binding.Source)
}

func (s *Service) headers(ctx context.Context, id string, binding api.BindingRequest) (map[string]string, error) {
	source := binding.Source
	headers := maps.Clone(source.Headers)
	if headers == nil {
		headers = map[string]string{}
	}
	if source.Auth.Type == "oauth" {
		sharedID, err := s.oauth.BindingID(ctx, id, binding)
		if err != nil {
			return nil, err
		}
		token, err := s.oauth.TokenForSource(ctx, sharedID, source)
		if errors.Is(err, oauth.ErrAuthorizationRequired) || errors.Is(err, oauth.ErrRevoked) {
			return nil, ErrAuthorization
		}
		if err != nil {
			return nil, err
		}
		headers["Authorization"] = "Bearer " + token
	}
	return headers, nil
}

func (s *Service) managementOK(r *http.Request) bool {
	return hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.config.ManagementToken))
}
