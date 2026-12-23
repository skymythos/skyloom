package managed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const errCodeToolDenied = -32003

// MintLeaseWithPolicy issues a short-lived MCP lease carrying optional Allow/Ask/Deny policies.
func (b *MCPBridge) MintLeaseWithPolicy(
	workspaceID, runID, nodeID string,
	attempt int,
	policies *ToolPolicySet,
) (string, string, error) {
	return b.mintLeaseWithApproval(workspaceID, runID, nodeID, attempt, policies, nil)
}

func (b *MCPBridge) mintLeaseWithApproval(workspaceID, runID, nodeID string, attempt int, policies *ToolPolicySet, approval *toolApprovalGrant) (string, string, error) {
	if !b.Enabled() {
		return "", "", fmt.Errorf("%w: mcp bridge internal base URL is not configured", ErrInvalidSpec)
	}
	now := b.nowTime()
	ttl := b.leaseTTL()
	lease := &mcpLease{
		workspaceID: workspaceID,
		runID:       runID,
		nodeID:      nodeID,
		attempt:     max(attempt, 1),
		expiresAt:   now.Add(ttl),
		policies:    cloneToolPolicySet(policies),
		approval:    approval,
	}
	token, err := b.encodeLeaseToken(lease)
	if err != nil {
		return "", "", err
	}
	b.mu.Lock()
	b.sweepExpiredLocked(now)
	b.leases[token] = lease
	b.mu.Unlock()
	return b.baseURL + managedMCPRoutePrefix + token, token, nil
}

// TakePendingApproval consumes and clears any pending ToolApprovalRequest recorded during the attempt.
func (b *MCPBridge) TakePendingApproval(token string) *ToolApprovalRequest {
	if b == nil || token == "" {
		return nil
	}
	b.mu.Lock()
	lease := b.leases[token]
	b.mu.Unlock()
	if lease == nil {
		return nil
	}
	lease.pendingApprovalMu.Lock()
	req := lease.pendingApproval
	lease.pendingApproval = nil
	lease.pendingApprovalMu.Unlock()
	return req
}

func filterAllowedTools(tools []mcpToolDefinition, policies *ToolPolicySet) []mcpToolDefinition {
	if policies == nil {
		return tools
	}
	filtered := make([]mcpToolDefinition, 0, len(tools))
	for _, tool := range tools {
		if policies.Evaluate(tool.Name) == ToolPolicyDeny {
			continue
		}
		filtered = append(filtered, tool)
	}
	return filtered
}

func (b *MCPBridge) enforceToolPolicy(
	ctx context.Context,
	lease *mcpLease,
	toolName string,
	rawArgs json.RawMessage,
) (handled bool, res *mcpToolCallResult, code int, errMsg string) {
	if lease == nil || lease.policies == nil {
		return false, nil, 0, ""
	}
	switch lease.policies.Evaluate(toolName) {
	case ToolPolicyDeny:
		return true, nil, errCodeToolDenied, fmt.Sprintf("%s: %s", ErrToolDenied.Error(), toolName)
	case ToolPolicyAsk:
		digest, err := api.ToolArgumentsHash(rawArgs)
		if err != nil {
			return true, nil, -32602, "invalid tool arguments"
		}
		if g := lease.approval; g != nil && g.Confirmed && g.NodeID == lease.nodeID && g.Attempt == lease.attempt &&
			g.matches("fusion-managed", toolName, digest) && b.store != nil {
			ok, err := b.store.advanceToolApproval(ctx, lease.workspaceID, lease.runID, *g)
			if err != nil {
				return true, nil, -32603, "tool approval unavailable"
			}
			if ok {
				return false, nil, 0, ""
			}
		}
		req := b.recordPendingToolApproval(lease, toolName, rawArgs)
		return true, mcpTextResult(struct {
			Status     string `json:"status"`
			ApprovalID string `json:"approval_id"`
			Tool       string `json:"tool"`
		}{
			Status:     "awaiting_approval",
			ApprovalID: req.ApprovalID,
			Tool:       req.ToolName,
		}), 0, ""
	default:
		return false, nil, 0, ""
	}
}

func (b *MCPBridge) recordPendingToolApproval(lease *mcpLease, toolName string, rawArgs json.RawMessage) *ToolApprovalRequest {
	req := &ToolApprovalRequest{
		FromBridge:    true,
		ApprovalID:    newApprovalID(),
		ToolName:      strings.TrimSpace(toolName),
		ArgumentsJSON: strings.TrimSpace(string(rawArgs)),
		NodeID:        lease.nodeID,
		Attempt:       lease.attempt,
		RequestedAt:   b.nowTime(),
	}
	lease.pendingApprovalMu.Lock()
	lease.pendingApproval = cloneToolApprovalRequest(req)
	lease.pendingApprovalMu.Unlock()
	lease.parkRequested.Store(true)
	return req
}

func newApprovalID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return "apr_" + hex.EncodeToString(raw[:])
}

func cloneToolPolicySet(p *ToolPolicySet) *ToolPolicySet {
	if p == nil {
		return nil
	}
	var servers map[string]*ToolPolicySet
	if len(p.Servers) > 0 {
		servers = make(map[string]*ToolPolicySet, len(p.Servers))
		for k, srv := range p.Servers {
			servers[k] = cloneToolPolicySet(srv)
		}
	}
	return &ToolPolicySet{
		Default: p.Default,
		Tools:   maps.Clone(p.Tools),
		Servers: servers,
	}
}
