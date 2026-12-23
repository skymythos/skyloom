package autopilot

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
)

func newID(prefix string) string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return prefix + "_" + hex.EncodeToString(raw[:])
}

func computeAgentDigest(agent ManagedAgent) string {
	copyForHash := cloneManagedAgent(agent)
	copyForHash.Revision = 0
	copyForHash.PublishedVersion = nil
	copyForHash.HasDraftChanges = false
	raw, _ := json.Marshal(copyForHash)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func mergeToolPolicies(bindings []MCPBinding) *managed.ToolPolicySet {
	return MergeToolPoliciesWithBaseline(bindings, nil, nil)
}

// MergeToolPoliciesWithBaseline merges Marketplace effective policies with per-binding
// ManagedAgent overrides while keeping per-server isolation. Bindings may only tighten the effective Marketplace rule.
func MergeToolPoliciesWithBaseline(
	bindings []MCPBinding,
	serverNames map[string]string,
	marketplacePolicies map[string]assetlibrary.MCPAssetPolicy,
) *managed.ToolPolicySet {
	if len(bindings) == 0 {
		return nil
	}
	mergedTop := make(map[string]managed.ToolPolicy)
	servers := make(map[string]*managed.ToolPolicySet, len(bindings))
	hasAnyRule := false

	for _, b := range bindings {
		base, hasBase := lookupBaselinePolicy(marketplacePolicies, b.MCPID)
		srvPolicy, bindingHasRule := buildBindingToolPolicySet(b, base, hasBase)
		hasAnyRule = hasAnyRule || bindingHasRule
		registerServerToolPolicy(servers, b.MCPID, serverNames[b.MCPID], srvPolicy)
		if len(bindings) == 1 && srvPolicy.Default == managed.ToolPolicyAllow {
			maps.Copy(mergedTop, srvPolicy.Tools)
		}
	}
	if !hasAnyRule && len(mergedTop) == 0 {
		return nil
	}
	if len(mergedTop) == 0 {
		mergedTop = nil
	}
	return &managed.ToolPolicySet{Default: managed.ToolPolicyAllow, Tools: mergedTop, Servers: servers}
}

func lookupBaselinePolicy(marketplacePolicies map[string]assetlibrary.MCPAssetPolicy, mcpID string) (assetlibrary.MCPAssetPolicy, bool) {
	if base, ok := marketplacePolicies[mcpID]; ok {
		return base, true
	}
	if assetID, _ := ParseMCPBindingAssetRef(mcpID); assetID != "" {
		base, ok := marketplacePolicies[assetID]
		return base, ok
	}
	return assetlibrary.MCPAssetPolicy{}, false
}

func buildBindingToolPolicySet(b MCPBinding, base assetlibrary.MCPAssetPolicy, hasBase bool) (*managed.ToolPolicySet, bool) {
	srvPolicy := &managed.ToolPolicySet{Default: managed.ToolPolicyAllow, Tools: make(map[string]managed.ToolPolicy)}
	if hasBase {
		if !base.Enabled {
			srvPolicy.Default = managed.ToolPolicyDeny
			return srvPolicy, true
		}
		srvPolicy.Default = managed.ToolPolicy(mcpassetpolicy.Restrict(string(base.DefaultPolicy), ""))
		for name, rule := range base.ToolPolicies {
			srvPolicy.Tools[name] = managed.ToolPolicy(mcpassetpolicy.Restrict(string(rule), ""))
		}
	}
	for name, override := range b.ToolPolicies {
		baseline, ok := srvPolicy.Tools[name]
		if !ok {
			baseline = srvPolicy.Default
		}
		srvPolicy.Tools[name] = managed.ToolPolicy(mcpassetpolicy.Restrict(string(baseline), string(override)))
	}
	return srvPolicy, srvPolicy.Default != managed.ToolPolicyAllow || len(srvPolicy.Tools) > 0
}

func registerServerToolPolicy(servers map[string]*managed.ToolPolicySet, mcpID, serverName string, pol *managed.ToolPolicySet) {
	servers[mcpID] = pol
	if srvName := strings.TrimSpace(serverName); srvName != "" && srvName != mcpID {
		servers[srvName] = &managed.ToolPolicySet{Default: pol.Default, Tools: maps.Clone(pol.Tools)}
	}
}

// ParseMCPBindingAssetRef extracts assetId and version from "mcp/<assetId>@<version>", "<assetId>@<version>", or "<assetId>".
func ParseMCPBindingAssetRef(raw string) (assetID string, version string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	trimmed = strings.TrimPrefix(trimmed, "mcp/")
	id, ver, hasVer := strings.Cut(trimmed, "@")
	id = strings.TrimSpace(id)
	ver = strings.TrimSpace(ver)
	if !hasVer || ver == "" {
		ver = "current"
	}
	return id, ver
}

func buildSessionInstructions(agent ManagedAgent) string {
	if instr := strings.TrimSpace(agent.Instructions); instr != "" {
		return instr
	}
	return strings.TrimSpace(agent.Responsibility)
}

func buildSessionPrompt(agent ManagedAgent, initialMessage string) string {
	var parts []string
	if instr := strings.TrimSpace(agent.Instructions); instr != "" {
		parts = append(parts, instr)
	} else if resp := strings.TrimSpace(agent.Responsibility); resp != "" {
		parts = append(parts, resp)
	}
	if msg := strings.TrimSpace(initialMessage); msg != "" {
		parts = append(parts, "Initial caller request:\n"+msg)
	}
	if len(parts) == 0 {
		return "Managed session ready."
	}
	return strings.Join(parts, "\n\n")
}

func projectSessionFromRun(sess Session, rec managed.RunRecord) Session {
	out := cloneSession(sess)
	out.Status = projectStatus(rec)
	out.TurnCount = rec.Result.TurnCount
	out.ActiveElapsedMs = rec.ActiveElapsedMs
	out.WaitRevision = rec.WaitRevision
	if tid := extractTraceID(rec.Result.TraceParent); tid != "" {
		out.TraceID = tid
	}
	var inTok, outTok, cacheRead, cacheWrite uint64
	for _, nr := range rec.Result.Nodes {
		inTok += nr.Usage.InputTokens
		outTok += nr.Usage.OutputTokens
		cacheRead += nr.Usage.CacheReadTokens
		cacheWrite += nr.Usage.CacheWriteTokens
	}
	out.InputTokens = inTok
	out.OutputTokens = outTok
	out.CacheReadTokens = cacheRead
	out.CacheWriteTokens = cacheWrite
	if rec.PendingApproval != nil {
		req := *rec.PendingApproval
		out.PendingApproval = &req
	} else {
		out.PendingApproval = nil
	}
	if rec.Result.LastApprovalDecision != nil {
		dec := *rec.Result.LastApprovalDecision
		out.LastApprovalDecision = &dec
	}
	out.ErrorMessage = rec.ErrorMessage
	if !rec.UpdatedAt.IsZero() && rec.UpdatedAt.After(out.UpdatedAt) {
		out.UpdatedAt = rec.UpdatedAt
	}
	return out
}

func summarizeSessionMessage(raw string) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(collapsed)
	if len(runes) <= 80 {
		return collapsed
	}
	return string(runes[:79]) + "…"
}

func extractTraceID(traceParent string) string {
	parts := strings.Split(strings.TrimSpace(traceParent), "-")
	if len(parts) < 4 || len(parts[1]) != 32 {
		return ""
	}
	return parts[1]
}

func projectStatus(rec managed.RunRecord) string {
	if rec.State == managed.StateWaiting {
		switch rec.WaitKind {
		case managed.WaitKindIdleWarm:
			return "idle_warm"
		case managed.WaitKindIdleCold:
			return "idle_cold"
		case managed.WaitKindApproval:
			return "waiting_approval"
		case managed.WaitKindNone, managed.WaitKindChildTask:
			return string(rec.State)
		}
	}
	return string(rec.State)
}

func mapManagedSessionErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, managed.ErrSessionBusy),
		errors.Is(err, managed.ErrApprovalPending),
		errors.Is(err, managed.ErrApprovalConflict):
		return ErrConflict
	case errors.Is(err, managed.ErrRunNotFound):
		return ErrNotFound
	case errors.Is(err, managed.ErrInvalidSpec):
		return ErrInvalid
	default:
		return err
	}
}

func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}
