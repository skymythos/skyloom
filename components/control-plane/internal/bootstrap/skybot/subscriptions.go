package skybot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// SubscriptionEndpoint resolves a user's personal sandbox endpoint for subscription queries.
type SubscriptionEndpoint interface {
	ConversationWorkspaceEndpoint(context.Context, identity.Principal) (string, uint64, error)
}

var subscriptionClient = safehttp.NewDirect(safehttp.DefaultTimeout)

// SubscriptionStatus queries or invokes a SkyBot personal subscription action on the user's sandbox.
func SubscriptionStatus(ctx context.Context, endpoint SubscriptionEndpoint, p identity.Principal, workspaceID, provider, action string) agentbotv1.SubscriptionStatus {
	status, _ := requestSubscription(ctx, endpoint, p, workspaceID, provider, action, "")
	return status
}

func requestSubscription(ctx context.Context, endpoint SubscriptionEndpoint, p identity.Principal, workspaceID, provider, action, callbackURL string) (agentbotv1.SubscriptionStatus, int) {
	unavailable := agentbotv1.SubscriptionStatus{Provider: provider, State: "unavailable"}
	if endpoint == nil || !canRequestSubscription(ctx, p, workspaceID) {
		return unavailable, http.StatusOK
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request := newSubscriptionRequest(ctx, endpoint, p, agentbotv1.SubscriptionRequest{
		WorkspaceID: workspaceID, Provider: provider, Action: action, CallbackURL: callbackURL,
	})
	if request == nil {
		return unavailable, http.StatusOK
	}
	result, err := subscriptionClient.Do(request)
	if err != nil {
		return unavailable, http.StatusOK
	}
	defer func() { _ = result.Body.Close() }()
	return decodeSubscriptionReply(result, provider, action, unavailable)
}

func decodeSubscriptionReply(result *http.Response, provider, action string, unavailable agentbotv1.SubscriptionStatus) (agentbotv1.SubscriptionStatus, int) {
	if result.StatusCode == http.StatusBadRequest && action == "callback" {
		return unavailable, http.StatusBadRequest
	}
	if result.StatusCode == http.StatusConflict && action != "status" {
		return unavailable, http.StatusConflict
	}
	if result.StatusCode != http.StatusOK {
		return unavailable, http.StatusOK
	}
	status, ok := readSubscriptionStatus(result.Body, provider, action)
	if !ok {
		return unavailable, http.StatusOK
	}
	return status, http.StatusOK
}

func canRequestSubscription(ctx context.Context, p identity.Principal, workspaceID string) bool {
	machine, _ := executionenvironment.Selected(ctx)
	_, pinned := executionenvironment.RuntimeConstraintFromContext(ctx)
	return machine == "" && !pinned && p.SubjectID != "" && !p.IsService() && p.CanAccessWorkspace(workspaceID)
}

func newSubscriptionRequest(ctx context.Context, endpoint SubscriptionEndpoint, p identity.Principal, input agentbotv1.SubscriptionRequest) *http.Request {
	base, generation, err := endpoint.ConversationWorkspaceEndpoint(ctx, p)
	if err != nil || generation == 0 {
		return nil
	}
	target, ok := subscriptionURL(base)
	if !ok {
		return nil
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "", bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	request.URL = target
	request.Host = target.Host
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-User", p.SubjectID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(generation, 10))
	if tokens, ok := endpoint.(interface {
		DaemonBearerToken(context.Context, identity.Principal, uint64) string
	}); ok {
		if tok := tokens.DaemonBearerToken(ctx, p, generation); tok != "" {
			request.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	return request
}

func subscriptionURL(base string) (*url.URL, bool) {
	target, err := url.Parse(base)
	if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" || strings.TrimPrefix(target.Path, "/") != "" {
		return nil, false
	}
	return &url.URL{Scheme: target.Scheme, Host: target.Host, Path: agentbotv1.SubscriptionPath}, true
}

func readSubscriptionStatus(body io.Reader, provider, action string) (agentbotv1.SubscriptionStatus, bool) {
	const maxStatusBytes = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(body, maxStatusBytes+1))
	var status agentbotv1.SubscriptionStatus
	if err != nil || len(raw) > maxStatusBytes || json.Unmarshal(raw, &status) != nil {
		return agentbotv1.SubscriptionStatus{}, false
	}
	if status.Provider != provider || status.Validate() != nil {
		return agentbotv1.SubscriptionStatus{}, false
	}
	if action == "logout" && status.State == "pending" {
		return agentbotv1.SubscriptionStatus{}, false
	}
	return status, true
}

// RegisterSubscriptionRoutes mounts SkyBot personal subscription routes on mux.
func RegisterSubscriptionRoutes(mux *http.ServeMux, endpoints SubscriptionEndpoint, browser *identity.SessionAuthenticator) {
	const path = "/api/v1/workspaces/{workspaceId}/skybot/subscriptions/{provider}"
	for _, route := range []struct{ pattern, action string }{
		{"GET " + path, "status"},
		{"POST " + path + "/login", "start"},
		{"POST " + path + "/callback", "callback"},
		{"POST " + path + "/cancel", "cancel"},
		{"DELETE " + path, "logout"},
	} {
		authenticated := browser.Middleware(subscriptionRouteHandler(endpoints, route.action))
		mux.HandleFunc(route.pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			authenticated.ServeHTTP(w, r)
		})
	}
}

// AGYConsumerSubscriptionAllowed 按部署形态判定是否开放个人 AGY 消费者订阅。
// 原因：多租户公有云 SaaS 严禁代理消费者个人订阅（见 AGY 合规条款与 Lean 4 定理 saas_forbids_consumer_agy），
// 仅在私有/单租户部署且未显式关闭时允许个人云端沙箱登录。
func AGYConsumerSubscriptionAllowed(lookup func(string) (string, bool)) bool {
	if raw, ok := lookup("FUSION_DEPLOYMENT_TOPOLOGY"); ok {
		if strings.EqualFold(strings.TrimSpace(raw), "saas") {
			return false
		}
	}
	if raw, ok := lookup("FUSION_AGY_CONSUMER_SUBSCRIPTION_ENABLED"); ok {
		if strings.EqualFold(strings.TrimSpace(raw), "false") || strings.TrimSpace(raw) == "0" {
			return false
		}
	}
	return true
}

func subscriptionRouteHandler(endpoints SubscriptionEndpoint, action string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, workspaceID, provider, ok := authorizeSubscriptionRequest(w, r, action)
		if !ok {
			return
		}
		callbackURL, valid := readCallbackURL(w, r, provider, action)
		if !valid {
			response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "skybot.subscription.invalid_callback", Info: "Invalid authorization callback URL."})
			return
		}
		value, status := requestSubscription(r.Context(), endpoints, p, workspaceID, provider, action, callbackURL)
		writeSubscriptionResponse(w, r, value, status)
	})
}

func authorizeSubscriptionRequest(w http.ResponseWriter, r *http.Request, action string) (identity.Principal, string, string, bool) {
	p, ok := identity.PrincipalFromContext(r.Context())
	workspaceID := r.PathValue("workspaceId")
	if !ok || p.IsService() || !p.CanAccessWorkspace(workspaceID) || !SameOriginSubscription(r) {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "skybot.subscription.forbidden"})
		return identity.Principal{}, "", "", false
	}
	provider := r.PathValue("provider")
	if !agentbotv1.IsSubscriptionProvider(provider) {
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "skybot.subscription.not_found"})
		return identity.Principal{}, "", "", false
	}
	if provider == agentbotv1.AGYSubscriptionProvider && !AGYConsumerSubscriptionAllowed(os.LookupEnv) {
		if action == "status" {
			response.OK(w, r, agentbotv1.SubscriptionStatus{Provider: provider, State: "unavailable"})
			return identity.Principal{}, "", "", false
		}
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "skybot.subscription.forbidden"})
		return identity.Principal{}, "", "", false
	}
	return p, workspaceID, provider, true
}

func writeSubscriptionResponse(w http.ResponseWriter, r *http.Request, value agentbotv1.SubscriptionStatus, status int) {
	switch status {
	case http.StatusBadRequest:
		response.Failure(w, r, response.Fault{Status: status, Code: "skybot.subscription.invalid_callback", Info: "Invalid authorization callback URL."})
	case http.StatusConflict:
		response.Failure(w, r, response.Fault{Status: status, Code: "skybot.subscription.in_use", Info: "The subscription is in use in your Sandbox."})
	default:
		response.OK(w, r, value)
	}
}

func readCallbackURL(w http.ResponseWriter, r *http.Request, provider, action string) (string, bool) {
	if action != "callback" {
		return "", true
	}
	if provider != agentbotv1.OpenAISubscriptionProvider &&
		provider != agentbotv1.ClaudeSubscriptionProvider &&
		provider != agentbotv1.AGYSubscriptionProvider {
		return "", false
	}
	var body struct {
		CallbackURL string `json:"callbackUrl"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
		return "", false
	}
	if _, err := agentbotv1.ParseSubscriptionCallbackURL(provider, body.CallbackURL); err != nil {
		return "", false
	}
	return strings.TrimSpace(body.CallbackURL), true
}

// SameOriginSubscription verifies the request passes strict same-origin browser checks.
func SameOriginSubscription(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "cross-site" || site == "same-site" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return r.Method == http.MethodGet
	}
	return len(origins) == 1 && (strings.EqualFold(origins[0], "https://"+r.Host) ||
		r.TLS == nil && strings.EqualFold(origins[0], "http://"+r.Host))
}
