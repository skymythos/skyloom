// Package sessionmcp exposes the platform tools authorized for an Agent Bot
// Turn through an authenticated, process-local Streamable HTTP MCP registry.
package sessionmcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	endpointPrefix = "/internal/v1/agent-session-mcp/"
	maxRecords     = 4096
	randomBytes    = 32
)

var (
	ErrInvalidConfig  = errors.New("session MCP registry configuration is invalid")
	ErrInvalidSession = errors.New("session MCP registration is invalid")
	ErrSessionActive  = errors.New("session MCP conversation already has an active turn")
	ErrRegistryFull   = errors.New("session MCP registry is full")
)

type Registry struct {
	baseURL        *url.URL
	mu             sync.RWMutex
	byConversation map[string]*record
	byLocator      map[string]*record
	nextGeneration uint64
}

type record struct {
	conversationID string
	locator        string
	token          string
	tokenHash      [sha256.Size]byte
	active         *activeTurn
}

type activeTurn struct {
	generation uint64
	turnID     string
	principal  iam.Principal
	ctx        context.Context
	cancel     context.CancelFunc
	handler    http.Handler
}

func New(baseURL string) (*Registry, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, ErrInvalidConfig
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return &Registry{baseURL: parsed, byConversation: make(map[string]*record), byLocator: make(map[string]*record)}, nil
}

func (registry *Registry) Open(ctx context.Context, principal iam.Principal, conversationID, turnID, workspaceID string, tools []agentruntime.RuntimeTool) (agentbotv1.MCPServer, func(), error) {
	conversationID, turnID, workspaceID = strings.TrimSpace(conversationID), strings.TrimSpace(turnID), strings.TrimSpace(workspaceID)
	if registry == nil || ctx == nil || ctx.Err() != nil || strings.TrimSpace(principal.SubjectID) == "" || conversationID == "" || turnID == "" || workspaceID == "" || len(tools) == 0 {
		return agentbotv1.MCPServer{}, nil, ErrInvalidSession
	}
	turnContext, cancel := context.WithCancel(ctx)
	boundTools, err := bindTurnContext(turnContext, tools)
	if err != nil {
		cancel()
		return agentbotv1.MCPServer{}, nil, ErrInvalidSession
	}
	server, err := platformmcp.NewServer(turnID, workspaceID, boundTools)
	if err != nil {
		cancel()
		return agentbotv1.MCPServer{}, nil, ErrInvalidSession
	}

	registry.mu.Lock()
	rec := registry.byConversation[conversationID]
	var token string
	if rec == nil {
		if len(registry.byConversation) >= maxRecords && !registry.evictIdleLocked() {
			registry.mu.Unlock()
			cancel()
			return agentbotv1.MCPServer{}, nil, ErrRegistryFull
		}
		locator, locatorErr := randomString()
		token, err = randomString()
		if locatorErr != nil || err != nil {
			registry.mu.Unlock()
			cancel()
			return agentbotv1.MCPServer{}, nil, ErrInvalidSession
		}
		rec = &record{conversationID: conversationID, locator: locator, token: token, tokenHash: sha256.Sum256([]byte(token))}
		registry.byConversation[conversationID] = rec
		registry.byLocator[locator] = rec
	} else {
		if rec.active != nil {
			registry.mu.Unlock()
			cancel()
			return agentbotv1.MCPServer{}, nil, ErrSessionActive
		}
		token = rec.token
	}
	registry.nextGeneration++
	generation := registry.nextGeneration
	capturedPrincipal, _ := iam.PrincipalFromContext(iam.WithPrincipal(ctx, principal))
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	locator := rec.locator
	rec.active = &activeTurn{
		generation: generation, turnID: turnID, principal: capturedPrincipal, ctx: turnContext, cancel: cancel,
		handler: withRequestID(mcpHandler, strings.Join([]string{conversationID, turnID, locator}, "\x00")),
	}
	registry.mu.Unlock()

	var once sync.Once
	closeSession := func() {
		once.Do(func() {
			registry.close(conversationID, generation)
		})
	}
	stopAutoClose := context.AfterFunc(ctx, closeSession)
	closeHandle := func() {
		stopAutoClose()
		closeSession()
	}
	endpointURL := *registry.baseURL
	endpointURL.Path = path.Join(endpointURL.Path, endpointPrefix, locator)
	return agentbotv1.MCPServer{Name: "skymythos-platform", URL: endpointURL.String(), ReadOnlyTools: readOnlyToolNames(tools), Headers: []agentbotv1.HTTPHeader{
		{Name: "Authorization", Value: "Bearer " + token},
		{Name: "X-Fusion-MCP-Catalog-SHA256", Value: catalogRevision(tools)},
	}}, closeHandle, nil
}

func readOnlyToolNames(tools []agentruntime.RuntimeTool) []string {
	var names []string
	for _, tool := range tools {
		definition := tool.Definition()
		if definition.Kind == agentruntime.RuntimeToolQuery {
			names = append(names, definition.ProviderName())
		}
	}
	sort.Strings(names)
	return names
}

func withRequestID(next http.Handler, scope string) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		request.Header.Del("X-Fusion-MCP-Request-ID")
		if request.Method == http.MethodPost && request.Body != nil {
			original := request.Body
			body, err := io.ReadAll(io.LimitReader(original, 2<<20+1))
			_ = original.Close()
			if err != nil {
				http.Error(writer, "invalid MCP request", http.StatusBadRequest)
				return
			}
			if len(body) > 2<<20 {
				http.Error(writer, "MCP request is too large", http.StatusRequestEntityTooLarge)
				return
			}
			request.Body = io.NopCloser(bytes.NewReader(body))
			var envelope struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(body, &envelope) == nil && len(envelope.ID) > 0 && string(envelope.ID) != "null" {
				digest := sha256.Sum256(append([]byte(scope+"\x00"), envelope.ID...))
				request.Header.Set("X-Fusion-MCP-Request-ID", base64.RawURLEncoding.EncodeToString(digest[:]))
			}
		}
		next.ServeHTTP(writer, request)
	})
}

func (registry *Registry) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if registry == nil || request == nil {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	locator, ok := endpointLocator(request.URL.Path)
	if !ok {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	token, ok := bearerToken(request.Header.Get("Authorization"))
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	hash := sha256.Sum256([]byte(token))
	registry.mu.RLock()
	rec := registry.byLocator[locator]
	if rec == nil || rec.active == nil || subtle.ConstantTimeCompare(hash[:], rec.tokenHash[:]) != 1 {
		registry.mu.RUnlock()
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	active := rec.active
	registry.mu.RUnlock()
	if active.ctx.Err() != nil {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithCancel(iam.WithPrincipal(request.Context(), active.principal))
	stop := context.AfterFunc(active.ctx, cancel)
	defer func() { stop(); cancel() }()
	active.handler.ServeHTTP(w, request.WithContext(ctx))
}

func (registry *Registry) close(conversationID string, generation uint64) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	rec := registry.byConversation[conversationID]
	if rec == nil || rec.active == nil || rec.active.generation != generation {
		return
	}
	rec.active.cancel()
	rec.active = nil
}

func (registry *Registry) evictIdleLocked() bool {
	for conversationID, rec := range registry.byConversation {
		if rec.active == nil {
			delete(registry.byConversation, conversationID)
			delete(registry.byLocator, rec.locator)
			return true
		}
	}
	return false
}

func randomString() (string, error) {
	value := make([]byte, randomBytes)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func endpointLocator(requestPath string) (string, bool) {
	if !strings.HasPrefix(requestPath, endpointPrefix) {
		return "", false
	}
	locator := strings.TrimPrefix(requestPath, endpointPrefix)
	return locator, locator != "" && !strings.Contains(locator, "/")
}

func bearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(strings.TrimSpace(header), " ")
	return token, found && strings.EqualFold(scheme, "Bearer") && token != "" && !strings.ContainsAny(token, " \t\r\n")
}

func bindTurnContext(turnContext context.Context, tools []agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, error) {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callContext context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		tool, ok := byName[call.Name]
		if !ok {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		ctx, cancel := context.WithCancel(callContext)
		stop := context.AfterFunc(turnContext, cancel)
		defer func() { stop(); cancel() }()
		return tool.Execute(ctx, call)
	}))
}

func catalogRevision(tools []agentruntime.RuntimeTool) string {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	for _, tool := range tools {
		definitions = append(definitions, tool.Definition())
	}
	sort.Slice(definitions, func(i, j int) bool { return definitions[i].ProviderName() < definitions[j].ProviderName() })
	encoded, _ := json.Marshal(definitions)
	digest := sha256.Sum256(encoded)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}
