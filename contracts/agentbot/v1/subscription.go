package agentbotv1

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

const (
	SubscriptionPath            = "/internal/v1/agent-subscriptions"
	OpenAISubscriptionProvider  = "openai"
	OpenAISubscriptionGatewayID = "sandbox-subscription:openai"
	ClaudeSubscriptionProvider  = "claude"
	AGYSubscriptionProvider     = "agy"
	QwenSubscriptionProvider    = "qwen"
	QwenSubscriptionGatewayID   = "sandbox-subscription:qwen"
)

// SubscriptionRequest addresses the owner's official client inside the
// selected development Sandbox. The transport authenticates owner and generation.
type SubscriptionRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Provider    string `json:"provider"`
	Action      string `json:"action"`
	CallbackURL string `json:"callbackUrl,omitempty"`
}

// SubscriptionStatus projects only what the Console needs to authorize a
// native client and choose a model. The client owns its credentials.
type SubscriptionStatus struct {
	Provider         string              `json:"provider"`
	State            string              `json:"state"`
	Revision         string              `json:"revision,omitempty"`
	AuthorizationURL string              `json:"authorizationUrl,omitempty"`
	UserCode         string              `json:"userCode,omitempty"`
	Models           []SubscriptionModel `json:"models,omitempty"`
}

type SubscriptionModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Validate rejects unexpected status fields before projecting a Runner response
// to the browser. Authorization URLs must lead to the official sign-in host.
func (s SubscriptionStatus) Validate() error {
	if s.Provider == ClaudeSubscriptionProvider || s.Provider == AGYSubscriptionProvider {
		return s.validateNativeStatus()
	}
	if (s.Provider != QwenSubscriptionProvider && s.Provider != OpenAISubscriptionProvider) || len(s.Models) > 128 {
		return errors.New("invalid subscription status")
	}
	if err := s.validateAccountState(); err != nil {
		return err
	}
	if s.hasUnexpectedAccountFields() {
		return errors.New("unexpected subscription fields")
	}
	return validateSubscriptionModels(s.Models)
}

func (s SubscriptionStatus) validateAccountState() error {
	switch s.State {
	case "pending":
		return s.validateAccountAuthorization()
	case "connected":
		if !subscriptionIdentifier(s.Revision, 128, "-_") || len(s.Models) == 0 {
			return errors.New("invalid subscription connection")
		}
	case "unavailable", "signed_out", "failed":
	default:
		return errors.New("invalid subscription state")
	}
	return nil
}

func (s SubscriptionStatus) validateAccountAuthorization() error {
	if s.AuthorizationURL != "" && !ValidSubscriptionAuthorizationURL(s.Provider, s.AuthorizationURL) {
		return errors.New("invalid subscription authorization URL")
	}
	if s.UserCode != "" && (s.Provider != QwenSubscriptionProvider || !subscriptionIdentifier(s.UserCode, 64, "-") || s.AuthorizationURL == "") {
		return errors.New("invalid subscription user code")
	}
	return nil
}

func (s SubscriptionStatus) hasUnexpectedAccountFields() bool {
	return s.State != "connected" && (s.Revision != "" || len(s.Models) != 0) ||
		s.State != "pending" && (s.AuthorizationURL != "" || s.UserCode != "")
}

func validateSubscriptionModels(models []SubscriptionModel) error {
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		if !subscriptionIdentifier(model.ID, 256, "-_./:") || seen[model.ID] || model.DisplayName == "" ||
			len(model.DisplayName) > 256 || strings.ContainsAny(model.DisplayName, "\x00\r\n") {
			return errors.New("invalid subscription model")
		}
		seen[model.ID] = true
	}
	return nil
}

func (s SubscriptionStatus) validateNativeStatus() error {
	if s.Revision != "" || s.UserCode != "" || len(s.Models) != 0 {
		return errors.New("unexpected native subscription fields")
	}
	switch s.State {
	case "pending":
		if s.AuthorizationURL == "" || ValidSubscriptionAuthorizationURL(s.Provider, s.AuthorizationURL) {
			return nil
		}
	case "connected", "signed_out", "failed", "unavailable":
		if s.AuthorizationURL == "" {
			return nil
		}
	}
	return errors.New("invalid native subscription state")
}

// IsSubscriptionProvider reports whether a provider has a native personal Sandbox login.
func IsSubscriptionProvider(provider string) bool {
	return provider == OpenAISubscriptionProvider ||
		provider == ClaudeSubscriptionProvider ||
		provider == AGYSubscriptionProvider ||
		provider == QwenSubscriptionProvider
}

// IsSandboxSubscriptionGateway reports whether gatewayID names a personal Sandbox subscription route.
func IsSandboxSubscriptionGateway(gatewayID string) bool {
	return gatewayID == QwenSubscriptionGatewayID || gatewayID == OpenAISubscriptionGatewayID
}

// ValidSubscriptionAuthorizationURL accepts the official subscription entry
// points. Loopback callbacks stay tied to the owner's Sandbox session.
func ValidSubscriptionAuthorizationURL(provider, value string) bool {
	link := subscriptionAuthorizationLink(value)
	if link == nil {
		return false
	}
	switch provider {
	case OpenAISubscriptionProvider:
		return validOpenAIAuthorizationURL(link)
	case ClaudeSubscriptionProvider:
		return link.Host == "claude.com" && link.Path == "/cai/oauth/authorize" &&
			nativeSubscriptionCallback(link, "/callback", "")
	case AGYSubscriptionProvider:
		return validAGYAuthorizationURL(link)
	case QwenSubscriptionProvider:
		return link.Host == "chat.qwen.ai" && link.Path != ""
	default:
		return false
	}
}

func validAGYAuthorizationURL(link *url.URL) bool {
	if link.Host != "accounts.google.com" || (link.Path != "/o/oauth2/v2/auth" && link.Path != "/o/oauth2/auth") {
		return false
	}
	query, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(query["redirect_uri"]) != 1 || query.Get("state") == "" || query.Get("code_challenge") == "" {
		return false
	}
	redirect := query.Get("redirect_uri")
	return validLoopbackCallbackURI(redirect, "/oauth2callback", true) ||
		validLoopbackCallbackURI(redirect, "/callback", true)
}

func validOpenAIAuthorizationURL(link *url.URL) bool {
	if link.Host != "auth.openai.com" || link.Path != "/api/accounts/authorize" {
		return false
	}
	query, err := url.ParseQuery(link.RawQuery)
	if err != nil || !hasValidPKCEQuery(query) || !validOpenAIClientID(query.Get("client_id")) {
		return false
	}
	return validLoopbackCallbackURI(query.Get("redirect_uri"), "/auth/callback", false)
}

func hasValidPKCEQuery(query url.Values) bool {
	return len(query["redirect_uri"]) == 1 && query.Get("response_type") == "code" &&
		query.Get("code_challenge_method") == "S256" && query.Get("state") != "" &&
		query.Get("nonce") != "" && query.Get("code_challenge") != ""
}

func validOpenAIClientID(clientID string) bool {
	return clientID == "dynamic_agent_client" || strings.HasPrefix(clientID, "oaiapp_")
}

// ParseSubscriptionCallbackURL validates an external browser loopback callback
// URL pasted by the user before forwarding it to the owner's Sandbox.
func ParseSubscriptionCallbackURL(provider, value string) (*url.URL, error) {
	link, ok := parseCallbackHTTPLink(value)
	if !ok || !matchesCallbackEndpoint(provider, link) {
		return nil, errors.New("invalid subscription callback URL")
	}
	if !hasValidCallbackQuery(link.RawQuery) {
		return nil, errors.New("invalid subscription callback parameters")
	}
	return link, nil
}

func parseCallbackHTTPLink(value string) (*url.URL, bool) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) == 0 || len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n\t\x00") {
		return nil, false
	}
	link, err := url.Parse(trimmed)
	if err != nil || link.Scheme != "http" || link.User != nil || link.Fragment != "" || link.RawPath != "" {
		return nil, false
	}
	return link, true
}

func hasValidCallbackQuery(rawQuery string) bool {
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query["state"]) != 1 || query.Get("state") == "" {
		return false
	}
	return query.Get("code") != "" || query.Get("error") != ""
}

func matchesCallbackEndpoint(provider string, link *url.URL) bool {
	port, err := strconv.ParseUint(link.Port(), 10, 16)
	if err != nil || port < 1024 {
		return false
	}
	switch provider {
	case OpenAISubscriptionProvider:
		return link.Hostname() == "127.0.0.1" && link.Path == "/auth/callback"
	case ClaudeSubscriptionProvider:
		host := link.Hostname()
		return (host == "localhost" || host == "127.0.0.1") && link.Path == "/callback"
	case AGYSubscriptionProvider:
		host := link.Hostname()
		return (host == "localhost" || host == "127.0.0.1") && (link.Path == "/oauth2callback" || link.Path == "/callback")
	default:
		return false
	}
}

func validLoopbackCallbackURI(raw, path string, allowLocalhost bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != path {
		return false
	}
	if !validLoopbackHost(u.Hostname(), allowLocalhost) {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && port >= 1024
}

func validLoopbackHost(host string, allowLocalhost bool) bool {
	return host == "127.0.0.1" || (allowLocalhost && host == "localhost")
}

func subscriptionAuthorizationLink(value string) *url.URL {
	if len(value) == 0 || len(value) > 4096 || strings.ContainsAny(value, "\r\n\t") {
		return nil
	}
	link, err := url.Parse(value)
	if err != nil || link.Scheme != "https" || link.User != nil || link.Fragment != "" || link.RawPath != "" {
		return nil
	}
	return link
}

func nativeSubscriptionCallback(link *url.URL, path, fixedPort string) bool {
	query, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(query["redirect_uri"]) != 1 || query.Get("state") == "" || query.Get("code_challenge") == "" {
		return false
	}
	address, loopback := strings.CutPrefix(query.Get("redirect_uri"), "http://localhost:")
	portText, matchesPath := strings.CutSuffix(address, path)
	port, err := strconv.ParseUint(portText, 10, 16)
	return loopback && matchesPath && err == nil && port >= 1024 && (fixedPort == "" || portText == fixedPort)
}

// ValidateSubscription validates a frozen model reference before admission or
// process launch. No upstream URL or credential travels with it.
func (m Model) ValidateSubscription(runtimeID string) error {
	var validRoute bool
	switch m.ProviderID {
	case QwenSubscriptionProvider:
		validRoute = runtimeID == QwenSubscriptionProvider && m.Protocol == "openai-chat-completions"
	case OpenAISubscriptionProvider:
		validRoute = (runtimeID == "pi" || runtimeID == "codex") && m.Protocol == "openai-responses"
	}
	if !validRoute || m.BaseURL != "" || m.APIKey != "" ||
		!subscriptionIdentifier(m.SubscriptionRevision, 128, "-_") ||
		!subscriptionIdentifier(m.ModelID, 256, "-_./:") {
		return errors.New("invalid Sandbox subscription model")
	}
	return nil
}

func subscriptionIdentifier(value string, maxBytes int, extra string) bool {
	const alphanumeric = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	if value == "" || len(value) > maxBytes {
		return false
	}
	for _, r := range value {
		if !strings.ContainsRune(alphanumeric, r) && !strings.ContainsRune(extra, r) {
			return false
		}
	}
	return true
}
