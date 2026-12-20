package sandboxsubscription

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/skybotplan"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type openAISubscriptionProxy struct {
	host           string
	server         *http.Server
	mu             sync.Mutex
	auth           *skybotplan.Authorization
	upstreamOrigin string
	terminalToken  string
	turnTokens     map[string]string
	models         []agentbotv1.SubscriptionModel
}

func newOpenAISubscriptionProxy(ctx context.Context) (*openAISubscriptionProxy, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &openAISubscriptionProxy{
		host:       listener.Addr().String(),
		turnTokens: make(map[string]string),
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	go safego.Run("sandboxsubscription.openai_proxy_serve", func() { _ = p.server.Serve(listener) })
	return p, nil
}

func (p *openAISubscriptionProxy) close() {
	if p == nil {
		return
	}
	p.clearAccount()
	_ = p.server.Close()
}

func (p *openAISubscriptionProxy) setAccount(auth *skybotplan.Authorization, upstreamOrigin string, models []agentbotv1.SubscriptionModel) (string, error) {
	token, err := randomProxyToken()
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.auth = auth
	p.upstreamOrigin = upstreamOrigin
	p.terminalToken = token
	p.turnTokens = make(map[string]string)
	p.models = append([]agentbotv1.SubscriptionModel(nil), models...)
	return token, nil
}

func (p *openAISubscriptionProxy) clearAccount() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.auth = nil
	p.upstreamOrigin = ""
	p.terminalToken = ""
	p.turnTokens = make(map[string]string)
	p.models = nil
}

func (p *openAISubscriptionProxy) issueTurn(modelID string) (string, string, func(), error) {
	token, err := randomProxyToken()
	if err != nil {
		return "", "", nil, err
	}
	p.mu.Lock()
	if p.auth == nil {
		p.mu.Unlock()
		return "", "", nil, errCodexProfile
	}
	p.turnTokens[token] = modelID
	p.mu.Unlock()
	release := func() {
		p.mu.Lock()
		delete(p.turnTokens, token)
		p.mu.Unlock()
	}
	return "http://" + p.host + "/v1", token, release, nil
}

func (p *openAISubscriptionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != p.host || r.Header.Get("Origin") != "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	auth, upstreamOrigin, allowedModel, models, ok := p.authorize(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.EscapedPath() == "/v1/models":
		writeOpenAIModelsJSON(w, models)
	case r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/responses":
		p.handleResponses(w, r, auth, upstreamOrigin, allowedModel)
	default:
		http.NotFound(w, r)
	}
}

func (p *openAISubscriptionProxy) handleResponses(w http.ResponseWriter, r *http.Request, auth *skybotplan.Authorization, upstreamOrigin, allowedModel string) {
	body, err := skybotplan.PrepareAgentSubscriptionResponses(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		http.Error(w, "invalid local inference payload", http.StatusBadRequest)
		return
	}
	if allowedModel != "" && !matchesRequestedModel(body, allowedModel) {
		http.Error(w, "requested model does not match session selection", http.StatusForbidden)
		return
	}
	token, err := auth.AccessToken(r.Context())
	if err != nil {
		http.Error(w, "subscription unavailable", http.StatusServiceUnavailable)
		return
	}
	skybotplan.ForwardSubscriptionResponses(r.Context(), w, body, auth.StreamClient(), upstreamOrigin, token)
}

func (p *openAISubscriptionProxy) authorize(r *http.Request) (*skybotplan.Authorization, string, string, []agentbotv1.SubscriptionModel, bool) {
	token := extractBearerToken(r)
	if token == "" {
		return nil, "", "", nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.auth == nil {
		return nil, "", "", nil, false
	}
	if p.terminalToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(p.terminalToken)) == 1 {
		return p.auth, p.upstreamOrigin, "", append([]agentbotv1.SubscriptionModel(nil), p.models...), true
	}
	for candidate, modelID := range p.turnTokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(candidate)) == 1 {
			return p.auth, p.upstreamOrigin, modelID, append([]agentbotv1.SubscriptionModel(nil), p.models...), true
		}
	}
	return nil, "", "", nil, false
}

func extractBearerToken(r *http.Request) string {
	if key := r.Header.Get("X-Api-Key"); key != "" {
		return key
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return bearer
}

func matchesRequestedModel(body []byte, allowed string) bool {
	var payload struct {
		Model string `json:"model"`
	}
	return json.Unmarshal(body, &payload) == nil && payload.Model == allowed
}

func writeOpenAIModelsJSON(w http.ResponseWriter, models []agentbotv1.SubscriptionModel) {
	type item struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	list := make([]item, 0, len(models))
	for _, m := range models {
		list = append(list, item{ID: m.ID, Object: "model", OwnedBy: "openai"})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": list})
}

func randomProxyToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
