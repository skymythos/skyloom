package managed

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

const (
	managedMCPRoutePrefix = "/internal/managed-mcp/"
	defaultMCPLeaseTTL    = 2 * time.Hour
)

// MCPBridgeConfig configures the control-plane HTTP MCP bridge for sandbox child-task tools.
type MCPBridgeConfig struct {
	DisableTaskCreation bool
	InternalBaseURL     string
	Store               Store
	Dispatcher          ChildTaskDispatcher
	DefaultTTL          time.Duration
	Now                 func() time.Time
	SigningKey          []byte
	SkillsCatalog       SkillCatalog
	SkillsPolicy        *mcpskills.Policy
}

type mcpLease struct {
	workspaceID       string
	runID             string
	nodeID            string
	attempt           int
	expiresAt         time.Time
	policies          *ToolPolicySet
	approval          *toolApprovalGrant
	callSeq           atomic.Int64
	parkRequested     atomic.Bool
	pendingApprovalMu sync.Mutex
	pendingApproval   *ToolApprovalRequest
}

// MCPBridge exposes per-attempt HTTP JSON-RPC 2.0 MCP endpoints under /internal/managed-mcp/{leaseToken}.
type MCPBridge struct {
	disableTaskCreation bool
	baseURL             string
	store               Store
	dispatcher          ChildTaskDispatcher
	defaultTTL          time.Duration
	now                 func() time.Time
	signingKey          []byte
	skillsCatalog       SkillCatalog
	skillsPolicy        mcpskills.Policy

	mu      sync.Mutex
	leases  map[string]*mcpLease
	revoked map[string]time.Time
}

// NewMCPBridge constructs an MCPBridge for sandboxed child-task orchestration tools.
func NewMCPBridge(cfg MCPBridgeConfig) *MCPBridge {
	ttl := cfg.DefaultTTL
	if ttl <= 0 {
		ttl = defaultMCPLeaseTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	policy := mcpskills.DefaultPolicy()
	if cfg.SkillsPolicy != nil {
		policy = *cfg.SkillsPolicy
	}
	return &MCPBridge{
		disableTaskCreation: cfg.DisableTaskCreation,
		baseURL:             strings.TrimRight(strings.TrimSpace(cfg.InternalBaseURL), "/"),
		store:               cfg.Store,
		dispatcher:          cfg.Dispatcher,
		defaultTTL:          ttl,
		now:                 nowFn,
		signingKey:          append([]byte(nil), cfg.SigningKey...),
		skillsCatalog:       cfg.SkillsCatalog,
		skillsPolicy:        policy,
		leases:              make(map[string]*mcpLease),
		revoked:             make(map[string]time.Time),
	}
}

// Enabled reports whether the bridge has an internal base URL configured for sandbox callbacks.
func (b *MCPBridge) Enabled() bool {
	return b != nil && b.baseURL != ""
}

// MintLease issues a short-lived MCP server URL and bearer token scoped to one node attempt.
func (b *MCPBridge) MintLease(workspaceID, runID, nodeID string, attempt int) (string, string, error) {
	return b.MintLeaseWithPolicy(workspaceID, runID, nodeID, attempt, nil)
}

type signedMCPLeaseClaims struct {
	WorkspaceID string             `json:"w"`
	RunID       string             `json:"r"`
	NodeID      string             `json:"n"`
	Attempt     int                `json:"a"`
	ExpiresUnix int64              `json:"e"`
	Nonce       string             `json:"j"`
	Policies    *ToolPolicySet     `json:"p,omitempty"`
	Approval    *toolApprovalGrant `json:"g,omitempty"`
}

func (b *MCPBridge) encodeLeaseToken(lease *mcpLease) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(raw[:])
	if len(b.signingKey) == 0 {
		return "fmcp_" + nonce, nil
	}
	payload, err := json.Marshal(signedMCPLeaseClaims{
		WorkspaceID: lease.workspaceID, RunID: lease.runID, NodeID: lease.nodeID,
		Attempt: lease.attempt, ExpiresUnix: lease.expiresAt.Unix(), Nonce: nonce,
		Policies: lease.policies, Approval: lease.approval,
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, b.signingKey)
	_, _ = mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return "fmcp_" + enc + "." + sig, nil
}

func (b *MCPBridge) decodeSignedLease(token string, now time.Time) (*mcpLease, bool) {
	if len(b.signingKey) == 0 || !strings.HasPrefix(token, "fmcp_") {
		return nil, false
	}
	enc, sig, ok := strings.Cut(strings.TrimPrefix(token, "fmcp_"), ".")
	if !ok || enc == "" || sig == "" {
		return nil, false
	}
	mac := hmac.New(sha256.New, b.signingKey)
	_, _ = mac.Write([]byte(enc))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil, false
	}
	var claims signedMCPLeaseClaims
	if json.Unmarshal(raw, &claims) != nil || now.Unix() > claims.ExpiresUnix {
		return nil, false
	}
	return &mcpLease{
		workspaceID: claims.WorkspaceID, runID: claims.RunID, nodeID: claims.NodeID,
		attempt: max(claims.Attempt, 1), expiresAt: time.Unix(claims.ExpiresUnix, 0).UTC(),
		policies: cloneToolPolicySet(claims.Policies), approval: claims.Approval,
	}, true
}

func (b *MCPBridge) nowTime() time.Time {
	if b != nil && b.now != nil {
		return b.now().UTC()
	}
	return time.Now().UTC()
}

func (b *MCPBridge) leaseTTL() time.Duration {
	if b != nil && b.defaultTTL > 0 {
		return b.defaultTTL
	}
	return defaultMCPLeaseTTL
}

func (b *MCPBridge) sweepExpiredLocked(now time.Time) {
	for tok, lease := range b.leases {
		if now.After(lease.expiresAt) {
			delete(b.leases, tok)
		}
	}
	for tok, exp := range b.revoked {
		if now.After(exp) {
			delete(b.revoked, tok)
		}
	}
}

// TakeParkSignal reports and resets whether a fusion_create_task(wait=true) parked the parent turn.
func (b *MCPBridge) TakeParkSignal(token string) bool {
	if b == nil || token == "" {
		return false
	}
	b.mu.Lock()
	lease := b.leases[token]
	b.mu.Unlock()
	if lease == nil {
		return false
	}
	return lease.parkRequested.Swap(false)
}

// RevokeLease invalidates a leased MCP token immediately when a node turn exits.
func (b *MCPBridge) RevokeLease(token string) {
	if b == nil || token == "" {
		return
	}
	now := b.nowTime()
	b.mu.Lock()
	delete(b.leases, token)
	if len(b.signingKey) > 0 {
		b.revoked[token] = now.Add(b.leaseTTL())
	}
	b.mu.Unlock()
}

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// ServeHTTP handles MCP HTTP JSON-RPC 2.0 requests for /internal/managed-mcp/{leaseToken}.
func (b *MCPBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	lease, ok := b.authenticateRequest(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req mcpRPCRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeMCPRPCError(w, req.ID, -32700, "invalid JSON-RPC payload")
		return
	}
	b.dispatchMethod(w, r.Context(), lease, req)
}

func (b *MCPBridge) authenticateRequest(r *http.Request) (*mcpLease, bool) {
	if !strings.HasPrefix(r.URL.Path, managedMCPRoutePrefix) {
		return nil, false
	}
	token := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, managedMCPRoutePrefix))
	if token == "" || strings.Contains(token, "/") {
		return nil, false
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" && !authorizedBearer(auth, token) {
		return nil, false
	}
	now := b.nowTime()
	b.mu.Lock()
	if _, isRevoked := b.revoked[token]; isRevoked {
		b.mu.Unlock()
		return nil, false
	}
	lease := b.leases[token]
	if lease != nil && now.After(lease.expiresAt) {
		delete(b.leases, token)
		lease = nil
	}
	if lease == nil {
		if verified, ok := b.decodeSignedLease(token, now); ok {
			b.leases[token] = verified
			lease = verified
		}
	}
	b.mu.Unlock()
	return lease, lease != nil
}

func (b *MCPBridge) dispatchMethod(w http.ResponseWriter, ctx context.Context, lease *mcpLease, req mcpRPCRequest) {
	switch req.Method {
	case "initialize":
		writeMCPRPCResult(w, req.ID, mcpInitializeResult{
			ProtocolVersion: "2024-11-05",
			Capabilities:    b.initializeCapabilities(),
			ServerInfo:      mcpServerInfo{Name: "fusion-managed", Version: "1.0.0"},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		writeMCPRPCResult(w, req.ID, struct {
			Tools []mcpToolDefinition `json:"tools"`
		}{Tools: b.toolsForLease(lease)})
	case "tools/call":
		res, code, errMsg := b.callTool(ctx, lease, req.Params)
		if errMsg != "" {
			writeMCPRPCError(w, req.ID, code, errMsg)
			return
		}
		writeMCPRPCResult(w, req.ID, res)
	case "skills/list":
		b.handleSkillsList(w, ctx, lease, req.ID)
	case "skills/get":
		b.handleSkillsGet(w, ctx, lease, req)
	case "resources/read":
		b.handleSkillResourceRead(w, ctx, lease, req)
	default:
		writeMCPRPCError(w, req.ID, -32601, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func managedMCPToolDefinitions() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "fusion_create_task",
			Description: "Create and dispatch a child Coding Task in the same workspace.",
			InputSchema: mcpToolInputSchema{
				Type: "object",
				Properties: map[string]mcpToolSchemaProperty{
					"title":   {Type: "string"},
					"prompt":  {Type: "string"},
					"flow_id": {Type: "string"},
					"wait":    {Type: "boolean"},
				},
				Required: []string{"prompt"},
			},
		},
		{
			Name:        "fusion_get_task",
			Description: "Read status and output of a child task dispatched by this run.",
			InputSchema: mcpToolInputSchema{
				Type:       "object",
				Properties: map[string]mcpToolSchemaProperty{"child_task_id": {Type: "string"}},
				Required:   []string{"child_task_id"},
			},
		},
	}
}

func (b *MCPBridge) callTool(ctx context.Context, lease *mcpLease, rawParams json.RawMessage) (*mcpToolCallResult, int, string) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, -32602, "invalid tools/call params"
	}
	if b.disableTaskCreation && params.Name == "fusion_create_task" {
		return nil, -32602, "task creation is unavailable for this bridge"
	}
	if handled, res, code, errMsg := b.enforceToolPolicy(ctx, lease, params.Name, params.Arguments); handled {
		return res, code, errMsg
	}
	switch params.Name {
	case "fusion_create_task":
		return b.handleCreateTaskTool(ctx, lease, params.Arguments)
	case "fusion_get_task":
		return b.handleGetTaskTool(ctx, lease, params.Arguments)
	default:
		return nil, -32602, fmt.Sprintf("unknown tool: %s", params.Name)
	}
}

func (b *MCPBridge) handleCreateTaskTool(ctx context.Context, lease *mcpLease, rawArgs json.RawMessage) (*mcpToolCallResult, int, string) {
	var args struct {
		Title  string `json:"title"`
		Prompt string `json:"prompt"`
		FlowID string `json:"flow_id"`
		Wait   bool   `json:"wait"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Prompt) == "" {
		return nil, -32602, "prompt is required"
	}
	if b.dispatcher == nil || b.store == nil {
		return nil, -32603, "child task dispatcher or store unavailable"
	}
	seq := lease.callSeq.Add(1)
	idem := fmt.Sprintf("mcp:%s:%s:%s:%d:%d", lease.workspaceID, lease.runID, lease.nodeID, lease.attempt, seq)
	childID, err := b.dispatcher.CreateChildTask(ctx, lease.workspaceID, idem, ChildTaskSpec{
		FlowID: strings.TrimSpace(args.FlowID),
		Title:  strings.TrimSpace(args.Title),
		Prompt: strings.TrimSpace(args.Prompt),
	})
	if err != nil {
		return nil, -32603, err.Error()
	}
	if _, err := b.store.RecordInvocation(ctx, InvocationRecord{
		WorkspaceID: lease.workspaceID, ParentRunID: lease.runID, NodeID: lease.nodeID,
		Attempt: lease.attempt, IdempotencyKey: idem, ChildTaskID: childID, State: InvocationPending,
	}); err != nil {
		return nil, -32603, err.Error()
	}
	if args.Wait {
		lease.parkRequested.Store(true)
	}
	return mcpTextResult(struct {
		ChildTaskID string `json:"child_task_id"`
		State       string `json:"state"`
		Wait        bool   `json:"wait"`
	}{ChildTaskID: childID, State: string(InvocationPending), Wait: args.Wait}), 0, ""
}

func (b *MCPBridge) handleGetTaskTool(ctx context.Context, lease *mcpLease, rawArgs json.RawMessage) (*mcpToolCallResult, int, string) {
	var args struct {
		ChildTaskID string `json:"child_task_id"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ChildTaskID) == "" {
		return nil, -32602, "child_task_id is required"
	}
	if b.store == nil {
		return nil, -32603, "store unavailable"
	}
	invs, err := b.store.ListInvocations(ctx, lease.workspaceID, lease.runID)
	if err != nil {
		return nil, -32603, err.Error()
	}
	for _, inv := range invs {
		if inv.ChildTaskID == strings.TrimSpace(args.ChildTaskID) {
			return mcpTextResult(struct {
				ChildTaskID string          `json:"child_task_id"`
				State       string          `json:"state"`
				Result      json.RawMessage `json:"result"`
			}{
				ChildTaskID: inv.ChildTaskID,
				State:       string(inv.State),
				Result:      json.RawMessage(inv.ResultJSON),
			}), 0, ""
		}
	}
	return nil, -32602, fmt.Sprintf("unknown child_task_id: %s", args.ChildTaskID)
}

func mcpTextResult(payload any) *mcpToolCallResult {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	return &mcpToolCallResult{Content: []mcpTextContent{{Type: "text", Text: string(raw)}}}
}

func writeMCPRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(mcpRPCResponse{JSONRPC: "2.0", ID: id, Result: result}); err != nil {
		http.Error(w, "encode rpc result", http.StatusInternalServerError)
	}
}

func writeMCPRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(mcpRPCErrorResponse{JSONRPC: "2.0", ID: id, Error: mcpRPCErrorBody{Code: code, Message: msg}}); err != nil {
		http.Error(w, "encode rpc error", http.StatusInternalServerError)
	}
}

func (b *MCPBridge) toolsForLease(lease *mcpLease) []mcpToolDefinition {
	tools := filterAllowedTools(managedMCPToolDefinitions(), lease.policies)
	if b.disableTaskCreation {
		return slices.DeleteFunc(tools, func(t mcpToolDefinition) bool { return t.Name == "fusion_create_task" })
	}
	return tools
}
