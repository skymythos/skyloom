// Package oauth 管理按授权身份隔离的 Web OAuth 授权；持久化层负责加密密钥和令牌。
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// ErrAuthorizationRequired 表示用户必须重新授权，依赖故障不会转换为此错误。
var ErrAuthorizationRequired = errors.New("oauth authorization required")

// ErrInvalidState 表示回调已消费、过期或不属于本次授权。
var ErrInvalidState = errors.New("oauth invalid or expired state")

// ErrRevoked 表示本连接已撤权，旧回调与旧刷新不能恢复授权。
var ErrRevoked = errors.New("oauth connection revoked")

// Manager 的全部可变授权事实位于 Store；多个实例可以共享同一个 Store。
type Manager struct {
	store    storage.Store
	client   *http.Client
	checkURL func(string) error
	now      func() time.Time
}

type clientConfig struct {
	SourceFingerprint string   `json:"source_fingerprint"`
	ClientID          string   `json:"client_id"`
	ClientSecret      string   `json:"client_secret,omitempty"`
	AuthorizationURL  string   `json:"authorization_url"`
	TokenURL          string   `json:"token_url"`
	AuthMethod        string   `json:"auth_method"`
	Resource          string   `json:"resource,omitempty"`
	Scopes            []string `json:"scopes,omitempty"`
}

type grant struct {
	Status          string       `json:"status"`
	Client          clientConfig `json:"client"`
	AccessToken     string       `json:"access_token,omitempty"`
	RefreshToken    string       `json:"refresh_token,omitempty"`
	ExpiresAt       time.Time    `json:"expires_at"`
	RefreshingUntil time.Time    `json:"refreshing_until"`
}

type pendingState struct {
	ConnectionID string       `json:"connection_id"`
	GrantVersion uint64       `json:"grant_version"`
	Client       clientConfig `json:"client"`
	CallbackURL  string       `json:"callback_url"`
	ReturnTo     string       `json:"return_to"`
	Verifier     string       `json:"verifier"`
	ExpiresAt    time.Time    `json:"expires_at"`
	Consumed     bool         `json:"consumed"`
}

// New 固定 15 秒 HTTP 预算、禁止重定向；checkURL 必须检查每个实际请求 URL。
// 例如两位用户的不同 connectionID 始终写入不同的授权记录。
func New(store storage.Store, client *http.Client, checkURL func(string) error) *Manager {
	safe := safehttp.CloneWithTimeout(client, 15*time.Second, true)
	return &Manager{store: store, client: safe, checkURL: checkURL, now: time.Now}
}

// Begin 仅供已绑定用户/空间/环境/资产及 OAuth 配置的可信控制面调用；新授权会替换旧授权代际。
// 返回浏览器跳转 URL，state 只保留哈希索引，十分钟后回调失败。
func (m *Manager) Begin(ctx context.Context, id string, source api.Source, callback, returnTo string) (api.OAuthBegin, error) {
	if id == "" || !validCallback(callback) || !validReturnTo(returnTo) {
		return api.OAuthBegin{}, errors.New("oauth invalid callback or binding")
	}
	config, err := m.configure(ctx, source, callback)
	if err != nil {
		return api.OAuthBegin{}, err
	}
	config.SourceFingerprint, err = sourceFingerprint(source)
	if err != nil {
		return api.OAuthBegin{}, err
	}
	state, err := randomSecret()
	if err != nil {
		return api.OAuthBegin{}, err
	}
	verifier, err := randomSecret()
	if err != nil {
		return api.OAuthBegin{}, err
	}
	version, err := m.replaceGrant(ctx, id, grant{Status: "authorization_required", Client: config})
	if err != nil {
		return api.OAuthBegin{}, err
	}
	pending := pendingState{id, version, config, callback, returnTo, verifier, m.now().Add(10 * time.Minute), false}
	if err = m.write(ctx, stateKey(state), pending, 0); err != nil {
		return api.OAuthBegin{}, err
	}
	target, err := authorizationURL(config, callback, state, verifier)
	return api.OAuthBegin{URL: target}, err
}

func authorizationURL(config clientConfig, callback, state, verifier string) (string, error) {
	target, err := url.Parse(config.AuthorizationURL)
	if err != nil {
		return "", errors.New("oauth invalid authorization endpoint")
	}
	query := target.Query()
	query.Set("response_type", "code")
	query.Set("client_id", config.ClientID)
	query.Set("redirect_uri", callback)
	query.Set("state", state)
	query.Set("code_challenge_method", "S256")
	challenge := sha256.Sum256([]byte(verifier))
	query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	if len(config.Scopes) > 0 {
		query.Set("scope", strings.Join(config.Scopes, " "))
	}
	if config.Resource != "" {
		query.Set("resource", config.Resource)
	}
	target.RawQuery = query.Encode()
	return target.String(), nil
}

// Finish 先以 CAS 单次消费 state，再交换 code；失败后必须重新 Begin。
// 与 Revoke 交错时，旧 GrantVersion 写入失败，不会复活令牌。
func (m *Manager) Finish(ctx context.Context, callback api.OAuthCallback) (api.OAuthFinished, error) {
	pending, err := m.consumeState(ctx, callback.State)
	if err != nil {
		return api.OAuthFinished{}, err
	}
	if callback.Error != "" || callback.Code == "" {
		return api.OAuthFinished{}, ErrAuthorizationRequired
	}
	current, version, err := m.readGrant(ctx, pending.ConnectionID)
	if err != nil {
		return api.OAuthFinished{}, err
	}
	if current.Status == "revoked" || version != pending.GrantVersion {
		return api.OAuthFinished{}, ErrRevoked
	}
	values := url.Values{"grant_type": {"authorization_code"}, "code": {callback.Code}, "redirect_uri": {pending.CallbackURL}, "code_verifier": {pending.Verifier}}
	token, err := m.exchange(ctx, pending.Client, values)
	if err != nil {
		return api.OAuthFinished{}, err
	}
	next := token.grant(pending.Client, "", m.now())
	if err = m.write(ctx, tokenKey(pending.ConnectionID), next, version); err != nil {
		if errors.Is(err, storage.ErrConflict) {
			return api.OAuthFinished{}, ErrRevoked
		}
		return api.OAuthFinished{}, err
	}
	return api.OAuthFinished{ReturnTo: pending.ReturnTo}, nil
}

func (m *Manager) consumeState(ctx context.Context, state string) (pendingState, error) {
	if state == "" || len(state) > 256 {
		return pendingState{}, ErrInvalidState
	}
	record, err := m.store.Get(ctx, stateKey(state))
	if errors.Is(err, storage.ErrNotFound) {
		return pendingState{}, ErrInvalidState
	}
	if err != nil {
		return pendingState{}, err
	}
	var pending pendingState
	if err = json.Unmarshal(record.Value, &pending); err != nil {
		return pending, errors.New("oauth corrupt state record")
	}
	if pending.Consumed || !m.now().Before(pending.ExpiresAt) {
		return pending, ErrInvalidState
	}
	pending.Consumed = true
	if err = m.write(ctx, stateKey(state), pending, record.Version); errors.Is(err, storage.ErrConflict) {
		return pending, ErrInvalidState
	}
	return pending, err
}

// Revoke 写持久化墓碑；已发出的刷新或回调随后只能得到 CAS 冲突。
func (m *Manager) Revoke(ctx context.Context, id string) error {
	_, err := m.replaceGrant(ctx, id, grant{Status: "revoked"})
	return err
}

// Status 返回 authorization_required、authorized 或 revoked；存储故障原样返回。
func (m *Manager) Status(ctx context.Context, id string) (string, error) {
	current, _, err := m.readGrant(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return "authorization_required", nil
	}
	if err != nil {
		return "", err
	}
	if current.Status == "authorized" && current.RefreshToken == "" && expired(current, m.now()) {
		return "authorization_required", nil
	}
	return current.Status, nil
}

func (m *Manager) readGrant(ctx context.Context, id string) (grant, uint64, error) {
	record, err := m.store.Get(ctx, tokenKey(id))
	if err != nil {
		return grant{}, 0, err
	}
	var value grant
	if json.Unmarshal(record.Value, &value) != nil {
		return value, 0, errors.New("oauth corrupt token record")
	}
	return value, record.Version, nil
}

func (m *Manager) replaceGrant(ctx context.Context, id string, next grant) (uint64, error) {
	for range 16 {
		_, version, err := m.readGrant(ctx, id)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return 0, err
		}
		err = m.write(ctx, tokenKey(id), next, version)
		if errors.Is(err, storage.ErrConflict) {
			continue
		}
		return version + 1, err
	}
	return 0, storage.ErrConflict
}

func (m *Manager) write(ctx context.Context, key string, value any, version uint64) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("oauth encode record: %w", err)
	}
	return m.store.Put(ctx, key, data, version)
}

func tokenKey(id string) string { return "oauth:token:" + id }
func stateKey(state string) string {
	sum := sha256.Sum256([]byte(state))
	return "oauth:state:" + hex.EncodeToString(sum[:])
}
func randomSecret() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}
func expired(value grant, now time.Time) bool {
	return !value.ExpiresAt.IsZero() && !now.Add(30*time.Second).Before(value.ExpiresAt)
}
func validReturnTo(value string) bool {
	return strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && !strings.Contains(value, "\\") && strings.IndexFunc(value, unicode.IsControl) < 0
}
func validCallback(value string) bool {
	target, err := url.Parse(value)
	if err != nil || target.Host == "" || target.User != nil || target.Fragment != "" {
		return false
	}
	host := target.Hostname()
	return target.Scheme == "https" || (target.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1"))
}
