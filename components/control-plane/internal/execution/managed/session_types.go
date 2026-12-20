package managed

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const (
	defaultSessionWarmIdleTTL        = 5 * time.Minute
	defaultSessionApprovalTimeoutTTL = 24 * time.Hour
)

var (
	// ErrApprovalConflict indicates the pending tool approval was superseded or already resolved.
	ErrApprovalConflict = errors.New("tool approval conflict or already resolved")
	// ErrSessionBusy indicates a new session turn cannot start while another turn is queued or running.
	ErrSessionBusy = errors.New("managed session is busy")
	// ErrApprovalPending indicates a session turn cannot advance until the pending approval is resolved.
	ErrApprovalPending = errors.New("managed session is waiting for approval")
	// ErrToolDenied indicates the MCP policy explicitly rejected a tool invocation.
	ErrToolDenied = errors.New("tool invocation denied by policy")
)

// WaitKind distinguishes why a managed run is currently parked in StateWaiting.
type WaitKind string

const (
	WaitKindNone      WaitKind = ""
	WaitKindChildTask WaitKind = "child_task"
	WaitKindApproval  WaitKind = "approval"
	WaitKindIdleWarm  WaitKind = "idle_warm"
	WaitKindIdleCold  WaitKind = "idle_cold"
)

// ToolPolicy classifies gateway enforcement for an MCP tool invocation.
type ToolPolicy string

const (
	ToolPolicyAllow ToolPolicy = "allow"
	ToolPolicyAsk   ToolPolicy = "ask"
	ToolPolicyDeny  ToolPolicy = "deny"
)

// ToolPolicySet configures per-tool Allow/Ask/Deny gates and an optional default fallback.
// Servers provides per-MCP-server isolation when multiple MCPs expose identical tool names.
type ToolPolicySet struct {
	Default ToolPolicy                `json:"default,omitempty"`
	Tools   map[string]ToolPolicy     `json:"tools,omitempty"`
	Servers map[string]*ToolPolicySet `json:"servers,omitempty"`
}

// Evaluate resolves the effective ToolPolicy for toolName, defaulting to ToolPolicyAllow.
func (p *ToolPolicySet) Evaluate(toolName string) ToolPolicy {
	if p == nil {
		return ToolPolicyAllow
	}
	name := strings.TrimSpace(toolName)
	if pol, ok := p.Tools[name]; ok && validToolPolicy(pol) {
		return pol
	}
	if validToolPolicy(p.Default) {
		return p.Default
	}
	return ToolPolicyAllow
}

// EvaluateServer resolves a named server or applies the strictest matching rule for an unqualified tool.
func (p *ToolPolicySet) EvaluateServer(serverName, toolName string) ToolPolicy {
	srv := strings.TrimSpace(serverName)
	tool := strings.TrimSpace(toolName)
	if tool == "" {
		return ToolPolicyDeny
	}
	if p == nil || len(p.Servers) == 0 {
		return p.Evaluate(tool)
	}
	if scoped := p.Servers[srv]; srv != "" && scoped != nil {
		return scoped.Evaluate(tool)
	}
	switch srv {
	case "fusion-managed":
		return p.Evaluate(tool)
	case "":
		return p.evaluateUnqualified(tool)
	default:
		return ToolPolicyDeny
	}
}

func (p *ToolPolicySet) evaluateUnqualified(tool string) ToolPolicy {
	result := p.Evaluate(tool)
	for _, scoped := range p.Servers {
		switch scoped.Evaluate(tool) {
		case ToolPolicyAllow:
			continue
		case ToolPolicyDeny:
			return ToolPolicyDeny
		case ToolPolicyAsk:
			if result == ToolPolicyAllow {
				result = ToolPolicyAsk
			}
		}
	}
	return result
}

// HasNonAllowRules reports whether any rule in this policy set can ask or deny.
func (p *ToolPolicySet) HasNonAllowRules() bool {
	if p == nil {
		return false
	}
	if p.Default == ToolPolicyAsk || p.Default == ToolPolicyDeny {
		return true
	}
	for _, pol := range p.Tools {
		if pol == ToolPolicyAsk || pol == ToolPolicyDeny {
			return true
		}
	}
	for _, srv := range p.Servers {
		if srv.HasNonAllowRules() {
			return true
		}
	}
	return false
}

func validToolPolicy(p ToolPolicy) bool {
	return p == ToolPolicyAllow || p == ToolPolicyAsk || p == ToolPolicyDeny
}

// SessionSpec configures multi-turn keepalive and approval timeout budgets for DomainSession runs.
type SessionSpec struct {
	WarmIdleTTLSeconds     int `json:"warmIdleTtlSeconds,omitempty"`
	ApprovalTimeoutSeconds int `json:"approvalTimeoutSeconds,omitempty"`
}

// WarmIdleTTL returns the warm sandbox retention window for idle_warm parking.
func (s *SessionSpec) WarmIdleTTL() time.Duration {
	if s != nil && s.WarmIdleTTLSeconds > 0 {
		return time.Duration(s.WarmIdleTTLSeconds) * time.Second
	}
	return defaultSessionWarmIdleTTL
}

// ApprovalTimeout returns how long a paused tool approval may remain pending before expiring.
func (s *SessionSpec) ApprovalTimeout() time.Duration {
	if s != nil && s.ApprovalTimeoutSeconds > 0 {
		return time.Duration(s.ApprovalTimeoutSeconds) * time.Second
	}
	return defaultSessionApprovalTimeoutTTL
}

// ToolApprovalRequest captures the frozen tool call context parked at WaitKindApproval.
type ToolApprovalRequest struct {
	FromBridge    bool      `json:"fromBridge,omitempty"`
	ApprovalID    string    `json:"approvalId"`
	ToolName      string    `json:"toolName"`
	ArgumentsJSON string    `json:"argumentsJson,omitempty"`
	NodeID        string    `json:"nodeId"`
	Attempt       int       `json:"attempt"`
	WaitRevision  uint64    `json:"waitRevision,omitempty"`
	RequestedAt   time.Time `json:"requestedAt"`
}

// ToolApprovalDecision records the winning human/API resolution for a pending ToolApprovalRequest.
type ToolApprovalDecision struct {
	ApprovalID string    `json:"approvalId"`
	ToolName   string    `json:"toolName,omitempty"`
	Approved   bool      `json:"approved"`
	ActorID    string    `json:"actorId,omitempty"`
	Channel    string    `json:"channel,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	ResolvedAt time.Time `json:"resolvedAt"`
}

func cloneToolApprovalRequest(req *ToolApprovalRequest) *ToolApprovalRequest {
	if req == nil {
		return nil
	}
	cp := *req
	return &cp
}

func cloneToolApprovalDecision(dec *ToolApprovalDecision) *ToolApprovalDecision {
	if dec == nil {
		return nil
	}
	cp := *dec
	return &cp
}

type toolApprovalGrant struct {
	ApprovalID    string `json:"approvalId"`
	NodeID        string `json:"nodeId"`
	Attempt       int    `json:"attempt"`
	ServerName    string `json:"serverName"`
	ToolName      string `json:"toolName"`
	ArgumentsHash string `json:"argumentsHash"`
	WriterEpoch   uint64 `json:"writerEpoch"`
	WaitRevision  uint64 `json:"waitRevision"`
	Confirmed     bool   `json:"confirmed"`
}

func newToolApprovalGrant(rec RunRecord, approved bool) (toolApprovalGrant, error) {
	req := rec.PendingApproval
	if !approved || req == nil || req.ApprovalID == "" || req.NodeID == "" || req.ToolName == "" {
		return toolApprovalGrant{}, nil
	}
	digest, err := api.ToolArgumentsHash(json.RawMessage(req.ArgumentsJSON))
	if err != nil {
		return toolApprovalGrant{}, err
	}
	server, tool := "", req.ToolName
	if req.FromBridge {
		server = "fusion-managed"
	} else if i := strings.LastIndexByte(tool, ':'); i >= 0 {
		server, tool = tool[:i], tool[i+1:]
	}
	return toolApprovalGrant{
		ApprovalID: req.ApprovalID, NodeID: req.NodeID, Attempt: max(req.Attempt, 1),
		ServerName: server, ToolName: tool, ArgumentsHash: digest, Confirmed: req.FromBridge,
		WriterEpoch: rec.WriterEpoch + 1, WaitRevision: rec.WaitRevision + 1,
	}, nil
}

func (g toolApprovalGrant) matches(server, tool, digest string) bool {
	return g.ApprovalID != "" && g.ServerName == server && g.ToolName == tool && g.ArgumentsHash == digest
}

func (g toolApprovalGrant) current(rec RunRecord) bool {
	return g.ApprovalID != "" && g.WriterEpoch == rec.WriterEpoch && g.WaitRevision == rec.WaitRevision
}

func (g toolApprovalGrant) next() toolApprovalGrant {
	if g.Confirmed {
		return toolApprovalGrant{}
	}
	g.Confirmed = true
	return g
}

func (g toolApprovalGrant) jsonValue() ([]byte, error) {
	if g.ApprovalID == "" {
		return nil, nil
	}
	return json.Marshal(g)
}
