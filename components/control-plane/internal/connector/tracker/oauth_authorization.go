package trackerconnector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
)

// AuthorizationBegin 是发起 Jira OAuth 授权的结果：浏览器打开
// AuthorizationURL 完成 Atlassian 同意页，ExpiresAt 之后 state 失效需重新发起。
type AuthorizationBegin struct {
	AuthorizationURL string    `json:"authorizationUrl"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

// AuthorizationCompletion 是 OAuth callback 完成后的结果。ReturnTo 是发起授权时
// 记录的站内路径，P5b 用它把浏览器送回原页面；不含任何 token。
type AuthorizationCompletion struct {
	UserID      string    `json:"-"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
	Revision    uint64    `json:"revision,omitempty"`
	CloudID     string    `json:"cloudId"`
	AccountID   string    `json:"accountId,omitempty"`
	ReturnTo    string    `json:"returnTo,omitempty"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// BeginAuthorization 为当前用户发起 Jira OAuth 2.0 (3LO) 授权。
//
// 输入：connectorID 是已启用的 jira connector；workspaceID 绑定的工作区；
// returnTo 是站内绝对路径（空表示不跳回）。服务从 context 读取当前用户。
// 输出：Atlassian authorize URL（含 PKCE S256、state 与部署配置的 redirect_uri）
// 与事务过期时间；state 只以 SHA-256 哈希入库，10 分钟 TTL、一次性消费。
// 失败：未认证 ErrForbidden；参数非法 ErrInvalid；connector 不存在/禁用
// ErrNotFound；非 jira ErrInvalid；OAuth app 配置或 redirect URI 缺失
// ErrUnavailable；KeyProvider 不可用 ErrUnavailable。
func (r *Registry) BeginAuthorization(ctx context.Context, connectorID, workspaceID, returnTo string) (AuthorizationBegin, error) {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) || !validReturnTo(returnTo) {
		return AuthorizationBegin{}, ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return AuthorizationBegin{}, err
	}
	if _, err = r.oauthConnector(ctx, connectorID); err != nil {
		return AuthorizationBegin{}, err
	}
	start, err := r.beginOAuthTransaction(ctx, connectorID, userID, workspaceID, returnTo)
	if err != nil {
		return AuthorizationBegin{}, err
	}
	return AuthorizationBegin{AuthorizationURL: start.url, ExpiresAt: start.expiresAt}, nil
}

// oauthTransactionStart 是已创建的一次性授权事务及对应的授权 URL。
type oauthTransactionStart struct {
	url       string
	expiresAt time.Time
}

// beginOAuthTransaction 生成 state/PKCE、加密 verifier、写入一次性事务并构造
// authorize URL。调用方必须已确认 connector 存在、启用且 OAuth app 已配置。
func (r *Registry) beginOAuthTransaction(ctx context.Context, connectorID, userID, workspaceID, returnTo string) (oauthTransactionStart, error) {
	config, err := r.loadOAuthConfig(ctx, connectorID)
	if err != nil {
		return oauthTransactionStart{}, err
	}
	redirectURI, err := r.oauthRedirectURI(ctx)
	if err != nil {
		return oauthTransactionStart{}, err
	}
	state, verifier, err := newOAuthSecrets()
	if err != nil {
		return oauthTransactionStart{}, err
	}
	stateHash := hashOAuthState(state)
	now := r.now().UTC()
	expiresAt := now.Add(oauthTransactionTTL)
	ciphertext, wrapped, keyVersion, err := r.wrapOAuthSecret(ctx, verifier, oauthTransactionAAD(stateHash, connectorID, userID))
	if err != nil {
		return oauthTransactionStart{}, err
	}
	if err = r.repository.SaveOAuthTransaction(ctx, oauthTransactionRecord{
		StateHash: stateHash, ConnectorID: connectorID, UserID: userID, WorkspaceID: workspaceID,
		VerifierCiphertext: ciphertext, VerifierWrappedDEK: wrapped, VerifierKeyVersion: keyVersion,
		ReturnTo: returnTo, RedirectURI: redirectURI, ExpiresAt: expiresAt, CreatedAt: now,
	}); err != nil {
		return oauthTransactionStart{}, err
	}
	authorizationURL, err := r.authorizationURL(config.ClientID, redirectURI, state, codeChallenge(verifier))
	if err != nil {
		return oauthTransactionStart{}, err
	}
	return oauthTransactionStart{url: authorizationURL, expiresAt: expiresAt}, nil
}

// CompleteAuthorization 完成 OAuth callback：消费 state、解密 PKCE verifier、
// 交换 token、发现 cloud id 并保存加密授权。
//
// 输入：connectorID 来自 callback 路径；state 是 Atlassian 回传的原值（只用于
// 计算哈希）；code 是授权码。无需 principal：事务已绑定发起用户与工作区。
// 输出：cloud id、account id（尽力从 access token JWT 解出）、returnTo 与 scope，
// 不含 token 明文。
// 失败：参数非法/state 不存在、已消费、过期或与 connector 不匹配 ErrInvalid；
// connector 被删除/禁用 ErrNotFound；OAuth 配置缺失 ErrUnavailable；token 或
// 站点查询被拒 ErrRemoteUnauthorized；远端故障 ErrRemoteUnavailable；
// 并发重新授权 ErrRevisionConflict。
func (r *Registry) CompleteAuthorization(ctx context.Context, connectorID, state, code string) (AuthorizationCompletion, error) {
	if !idPattern.MatchString(connectorID) || !validOAuthState(state) || !validOAuthCode(code) {
		return AuthorizationCompletion{}, ErrInvalid
	}
	transaction, err := r.repository.TakeOAuthTransaction(ctx, hashOAuthState(state))
	if errors.Is(err, ErrNotFound) {
		return AuthorizationCompletion{}, ErrInvalid
	}
	if err != nil {
		return AuthorizationCompletion{}, err
	}
	if transaction.ConnectorID != connectorID || r.now().UTC().After(transaction.ExpiresAt) {
		return AuthorizationCompletion{}, ErrInvalid
	}
	grant, err := r.completeOAuthExchange(ctx, transaction, code)
	if err != nil {
		return AuthorizationCompletion{}, err
	}
	return AuthorizationCompletion{
		UserID:      grant.UserID,
		WorkspaceID: grant.WorkspaceID,
		Revision:    grant.Revision,
		CloudID:     grant.CloudID,
		AccountID:   grant.AccountID,
		ReturnTo:    transaction.ReturnTo,
		Scopes:      oauthScopes(grant.Scopes),
		ExpiresAt:   grant.ExpiresAt,
	}, nil
}

// completeOAuthExchange 在已消费的事务上执行 token 交换、cloud id 发现与授权保存。
func (r *Registry) completeOAuthExchange(ctx context.Context, transaction oauthTransactionRecord, code string) (oauthGrantRecord, error) {
	connector, err := r.oauthConnector(ctx, transaction.ConnectorID)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	config, err := r.loadOAuthConfig(ctx, connector.ID)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	redirectURI := transaction.RedirectURI
	if redirectURI == "" || !validOAuthEndpoint(redirectURI) {
		return oauthGrantRecord{}, ErrInvalid
	}
	verifier, err := r.unwrapOAuthSecret(ctx, transaction.VerifierCiphertext, transaction.VerifierWrappedDEK,
		transaction.VerifierKeyVersion, oauthTransactionAAD(transaction.StateHash, transaction.ConnectorID, transaction.UserID))
	if err != nil {
		return oauthGrantRecord{}, ErrInvalid
	}
	tokens, err := r.exchangeAuthorizationCode(ctx, config, code, redirectURI, verifier)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	resources, err := r.accessibleResources(ctx, tokens.AccessToken)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	resource, err := pickAccessibleResource(resources, connector.BaseURL)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	expected, err := r.grantRevision(ctx, connector.ID, transaction.UserID, transaction.WorkspaceID)
	if err != nil {
		return oauthGrantRecord{}, err
	}
	return r.saveOAuthGrant(ctx, connector.ID, transaction.UserID, transaction.WorkspaceID, tokens, resource.ID, jwtSubject(tokens.AccessToken), expected)
}

// oauthConnector 读取并校验 OAuth 流程可用的 connector：存在、启用且 provider=jira。
func (r *Registry) oauthConnector(ctx context.Context, connectorID string) (Connector, error) {
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if err != nil {
		return Connector{}, err
	}
	if !connector.Enabled {
		return Connector{}, ErrNotFound
	}
	if connector.Provider != ProviderJira {
		return Connector{}, ErrInvalid
	}
	return connector, nil
}

// oauthRedirectURI 返回部署配置的 callback 地址；缺失或非法时 OAuth 流程不可用。
func (r *Registry) oauthRedirectURI(ctx context.Context) (string, error) {
	value := strings.TrimSpace(r.oauth.RedirectURI)
	if value == "" && r.oauth.ResolveRedirectURI != nil {
		var err error
		value, err = r.oauth.ResolveRedirectURI(ctx)
		if err != nil {
			return "", err
		}
		value = strings.TrimSpace(value)
	}
	if value == "" || !validOAuthEndpoint(value) {
		return "", ErrUnavailable
	}
	return value, nil
}

// authorizationURL 在部署配置的 authorize 端点上构造 3LO 授权 URL。
func (r *Registry) authorizationURL(clientID, redirectURI, state, challenge string) (string, error) {
	endpoint, err := url.Parse(r.oauth.AuthorizeURL)
	if err != nil || endpoint.Host == "" {
		return "", ErrUnavailable
	}
	query := endpoint.Query()
	query.Set("audience", jiraOAuthAudience)
	query.Set("client_id", clientID)
	query.Set("scope", jiraOAuthScopes)
	query.Set("redirect_uri", redirectURI)
	query.Set("state", state)
	query.Set("response_type", "code")
	query.Set("prompt", "consent")
	query.Set("code_challenge", challenge)
	query.Set("code_challenge_method", "S256")
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// newOAuthSecrets 生成 state 与 PKCE code_verifier（各 32 字节随机数的
// base64url 无填充编码）。
func newOAuthSecrets() (string, string, error) {
	state, err := randomURLToken(oauthStateBytes)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLToken(oauthVerifierBytes)
	if err != nil {
		return "", "", err
	}
	return state, verifier, nil
}

// randomURLToken 返回 size 字节随机数的 base64url 无填充编码。
func randomURLToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

// codeChallenge 计算 PKCE S256 challenge：BASE64URL(SHA256(verifier))。
func codeChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// hashOAuthState 返回 state 的 SHA-256 十六进制串；数据库不保存 state 原文。
func hashOAuthState(state string) string {
	digest := sha256.Sum256([]byte(state))
	return hex.EncodeToString(digest[:])
}

// validWorkspaceID 校验工作区 ID：非空、≤100、无空白/控制字符/路径分隔符。
func validWorkspaceID(value string) bool {
	if value == "" || len(value) > 100 || value == "." || value == ".." {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		return r <= 0x20 || r == 0x7f || strings.ContainsRune("/\\?#", r)
	})
}

// validReturnTo 只允许站内绝对路径：以单个 "/" 开头、≤512 字节、无控制字符；
// 拒绝 "//evil.example"、"https://evil.example" 等协议相对/绝对跳转。
func validReturnTo(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > oauthMaxReturnToBytes || strings.TrimSpace(value) != value {
		return false
	}
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.HasPrefix(value, "/\\") {
		return false
	}
	return !strings.ContainsFunc(value, isControlRune)
}

// validOAuthState 校验 state 长度与非控制字符；不回显内容。
func validOAuthState(value string) bool {
	return len(value) >= 16 && len(value) <= oauthMaxStateBytes && !strings.ContainsFunc(value, isControlRune)
}

// validOAuthCode 校验授权码长度与非控制字符。
func validOAuthCode(value string) bool {
	return len(value) >= 1 && len(value) <= oauthMaxCodeBytes && !strings.ContainsFunc(value, isControlRune)
}
