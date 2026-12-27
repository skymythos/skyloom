package application

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const (
	larkBotNameSuccessTTL = 5 * time.Minute
	larkBotNameFailureTTL = time.Minute
	larkBotNameTimeout    = 3 * time.Second
	larkBotNameMaxBody    = 1 << 20
)

type cachedBotName struct {
	name      string
	expiresAt time.Time
}

// larkBotNameResolver 自动识别平台飞书/Lark 机器人的展示名称并按租户应用缓存。
// 离线或接口失败时返回空串，由调用方安全回退到默认名称而不阻塞消息收发。
type larkBotNameResolver struct {
	client           *http.Client
	now              func() time.Time
	lookupConnection func(context.Context, string) string

	flight resilience.Singleflight[string, string]
	mu     sync.Mutex
	cache  map[string]cachedBotName
}

func newLarkBotNameResolver() *larkBotNameResolver {
	return &larkBotNameResolver{
		client: safehttp.NewDirect(larkBotNameTimeout),
		now:    func() time.Time { return time.Now().UTC() },
		cache:  map[string]cachedBotName{},
	}
}

func (r *larkBotNameResolver) Resolve(ctx context.Context, config larkChannelBootstrap) string {
	if direct, ok := r.resolveDirect(ctx, config); ok {
		return direct
	}
	if r == nil || (strings.TrimSpace(config.Provider) != "" && !imgateway.IsLarkProvider(config.Provider)) {
		return ""
	}
	origin, ok := r.originFor(config)
	appID, appSecret := strings.TrimSpace(config.AppID), strings.TrimSpace(config.AppSecret)
	if !ok || appID == "" || appSecret == "" {
		return ""
	}
	key := origin + "\x00" + appID
	if cached, hit := r.lookup(key, r.now()); hit {
		return cached
	}
	name, _, err := r.flight.Do(ctx, key, func(flightCtx context.Context) (string, error) {
		if cached, hit := r.lookup(key, r.now()); hit {
			return cached, nil
		}
		fetched, resolved := r.fetchBotName(flightCtx, origin, appID, appSecret)
		ttl := larkBotNameFailureTTL
		if resolved && fetched != "" {
			ttl = larkBotNameSuccessTTL
		}
		r.store(key, fetched, r.now().Add(ttl))
		return fetched, nil
	})
	if err != nil {
		return ""
	}
	return name
}

func (r *larkBotNameResolver) resolveDirect(ctx context.Context, config larkChannelBootstrap) (string, bool) {
	if r != nil && r.lookupConnection != nil && strings.TrimSpace(config.AppSecret) == "" && strings.TrimSpace(config.ConnectionID) != "" {
		if live := workspaceagent.CleanBotDisplayName(r.lookupConnection(ctx, config.ConnectionID)); live != "" {
			return live, true
		}
	}
	if explicit := workspaceagent.CleanBotDisplayName(config.BotDisplayName); explicit != "" {
		return explicit, true
	}
	return "", false
}

func (r *larkBotNameResolver) originFor(config larkChannelBootstrap) (string, bool) {
	origin := strings.TrimRight(strings.TrimSpace(config.Domain), "/")
	if override := enterpriseconnector.OpenBaseURLOverride(); override != "" {
		origin = override
	}
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", false
	}
	return origin, true
}

func (r *larkBotNameResolver) lookup(key string, now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	return entry.name, ok && now.Before(entry.expiresAt)
}

func (r *larkBotNameResolver) store(key, name string, expiresAt time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = map[string]cachedBotName{}
	}
	r.cache[key] = cachedBotName{name: name, expiresAt: expiresAt}
}

func (r *larkBotNameResolver) fetchBotName(ctx context.Context, origin, appID, appSecret string) (string, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, larkBotNameTimeout)
	defer cancel()
	token, ok := r.fetchTenantToken(reqCtx, origin, appID, appSecret)
	if !ok {
		return "", false
	}
	request, err := http.NewRequestWithContext(reqCtx, http.MethodGet, origin+"/open-apis/bot/v3/info", nil)
	if err != nil {
		return "", false
	}
	request.Header.Set("Authorization", "Bearer "+token)
	var response struct {
		Code *int `json:"code"`
		Bot  struct {
			OpenID  string `json:"open_id"`
			AppName string `json:"app_name"`
		} `json:"bot"`
	}
	if !r.doJSON(request, &response) || response.Code == nil || *response.Code != 0 {
		return "", false
	}
	return workspaceagent.CleanBotDisplayName(response.Bot.AppName), true
}

func (r *larkBotNameResolver) fetchTenantToken(ctx context.Context, origin, appID, appSecret string) (string, bool) {
	body, err := json.Marshal(map[string]string{"app_id": appID, "app_secret": appSecret})
	if err != nil {
		return "", false
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", false
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	var response struct {
		Code  *int   `json:"code"`
		Token string `json:"tenant_access_token"`
	}
	if !r.doJSON(request, &response) || response.Code == nil || *response.Code != 0 {
		return "", false
	}
	token := strings.TrimSpace(response.Token)
	return token, token != ""
}

func (r *larkBotNameResolver) doJSON(request *http.Request, target any) bool {
	if r.client == nil {
		return false
	}
	response, err := r.client.Do(request)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return false
	}
	payload, err := safeio.ReadAllLimit(response.Body, larkBotNameMaxBody)
	return err == nil && json.Unmarshal(payload, target) == nil
}
