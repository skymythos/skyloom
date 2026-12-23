package mcpcrop

import (
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
)

// ValidateArtifactConfigurationSelection 校验任务选定制品均已锁定且 MCP allowedTools 合法。
func ValidateArtifactConfigurationSelection(selection artifactruntime.Selection, lock sandbox.CapabilityLock) error {
	if strings.TrimSpace(selection.EnvironmentID) == "" || len(selection.Artifacts) == 0 || len(selection.Artifacts) > 32 {
		return artifactruntime.ErrPayload
	}
	allowed := collectAllowedArtifacts(lock)
	seen := map[string]struct{}{}
	for _, binding := range selection.Artifacts {
		if err := validateSelectedBinding(binding, allowed, seen); err != nil {
			return err
		}
	}
	return nil
}

func collectAllowedArtifacts(lock sandbox.CapabilityLock) map[string]struct{} {
	allowed := make(map[string]struct{}, len(lock.Skills)+len(lock.LocalMCP)+len(lock.RemoteMCP)+len(lock.StdioMCP))
	for _, skill := range lock.Skills {
		allowed["skill\x00"+skill.ID+"\x00"+skill.Version] = struct{}{}
	}
	for _, server := range lock.LocalMCP {
		addAllowedMCPVersion(allowed, server.ID, server.Version)
	}
	for _, server := range lock.RemoteMCP {
		addAllowedMCPVersion(allowed, server.ID, server.Version)
	}
	for _, server := range lock.StdioMCP {
		addAllowedMCPVersion(allowed, server.ID, server.Version)
	}
	return allowed
}

func addAllowedMCPVersion(allowed map[string]struct{}, id, version string) {
	allowed["mcp\x00"+id+"\x00"+version] = struct{}{}
	allowed["mcp\x00"+id+"\x00current"] = struct{}{}
}

func validateSelectedBinding(binding artifactruntime.Binding, allowed, seen map[string]struct{}) error {
	if binding.Kind == "agent" {
		return errors.New("workflow has no frozen Agent Hub artifact reference")
	}
	if binding.TemplateVersion == "" {
		return artifactruntime.ErrPayload
	}
	key := binding.Kind + "\x00" + binding.ID + "\x00" + binding.Version
	if _, ok := allowed[key]; !ok {
		return fmt.Errorf("artifact %s@%s is not locked by the Workflow", binding.ID, binding.Version)
	}
	if err := ValidateBindingAllowedTools(binding); err != nil {
		return err
	}
	if binding.Kind == "mcp" {
		key = "mcp\x00" + binding.ID
	}
	if _, duplicate := seen[key]; duplicate {
		return fmt.Errorf("duplicate artifact configuration %s@%s", binding.ID, binding.Version)
	}
	seen[key] = struct{}{}
	return nil
}

// ValidateBindingAllowedTools 校验 Task 选定绑定的允许工具列表字段。
func ValidateBindingAllowedTools(binding artifactruntime.Binding) error {
	if err := binding.ValidateMCPToolScope(); err != nil {
		return fmt.Errorf("artifact %s@%s allowedTools: %w", binding.ID, binding.Version, err)
	}
	return nil
}

func ApplyFlowMCPToolScopes(selection *artifactruntime.Selection, frozenFlow *flowplanner.Snapshot, lock sandbox.CapabilityLock) *artifactruntime.Selection {
	if selection == nil || len(selection.Artifacts) == 0 {
		return selection
	}
	serverNamesByID := collectMCPServerNamesByID(lock)
	cloned := artifactruntime.CloneSelection(selection)
	for i := range cloned.Artifacts {
		narrowBindingByFlow(&cloned.Artifacts[i], frozenFlow, serverNamesByID[cloned.Artifacts[i].ID])
	}
	return cloned
}

func collectMCPServerNamesByID(lock sandbox.CapabilityLock) map[string]map[string]struct{} {
	out := map[string]map[string]struct{}{}
	add := func(id, serverName string) {
		if id == "" || serverName == "" {
			return
		}
		if out[id] == nil {
			out[id] = map[string]struct{}{}
		}
		out[id][serverName] = struct{}{}
	}
	for _, s := range lock.RemoteMCP {
		add(s.ID, s.ServerName)
	}
	for _, s := range lock.LocalMCP {
		add(s.ID, s.ServerName)
	}
	for _, s := range lock.StdioMCP {
		add(s.ID, s.ServerName)
	}
	return out
}

func narrowBindingByFlow(binding *artifactruntime.Binding, frozenFlow *flowplanner.Snapshot, serverNames map[string]struct{}) {
	if binding.Kind != "mcp" {
		return
	}
	if _, err := uuid.Parse(binding.ID); err == nil {
		binding.EnforceMCPToolPolicies = true
	}
	if frozenFlow == nil {
		return
	}
	for _, worknode := range frozenFlow.WorkNodes {
		for _, raw := range worknode.MCP {
			if !mcpRefMatchesBinding(raw, binding.ID, serverNames) {
				continue
			}
			if configured := worknode.MCPAllowedTools[raw]; configured != nil {
				if binding.AllowedTools == nil {
					binding.AllowedTools = append([]string{}, configured...)
				} else {
					binding.AllowedTools = intersectAllowedTools(binding.AllowedTools, configured)
				}
			}
			name, version, ok := strings.Cut(strings.TrimPrefix(raw, "mcp/"), "@")
			if ok {
				mergeNodePolicies(binding, worknode.EmployeeMCPToolPolicies[mcpassetpolicy.BindingKey("", name, version)])
			}
		}
	}
	if len(binding.AllowedTools) > 1 {
		sort.Strings(binding.AllowedTools)
	}
}

func mergeNodePolicies(binding *artifactruntime.Binding, policies map[string]string) {
	if len(policies) == 0 {
		return
	}
	if binding.MCPToolPolicies == nil {
		binding.MCPToolPolicies = maps.Clone(policies)
		return
	}
	for name, policy := range policies {
		binding.MCPToolPolicies[name] = mcpassetpolicy.Restrict(binding.MCPToolPolicies[name], policy)
	}
}

func ValidateFlowMCPToolEnforcement(selection *artifactruntime.Selection, frozenFlow *flowplanner.Snapshot, lock sandbox.CapabilityLock) error {
	if frozenFlow == nil {
		return nil
	}
	serverNamesByID := collectMCPServerNamesByID(lock)
	for _, worknode := range frozenFlow.WorkNodes {
		for _, raw := range worknode.MCP {
			if worknode.MCPAllowedTools[raw] == nil && !mcpassetpolicy.RestrictsTools(worknode.EmployeeMCPToolPolicies["mcp/"+strings.TrimPrefix(raw, "mcp/")]) {
				continue
			}
			if !configuredGatewayMCP(selection, raw, serverNamesByID) {
				return fmt.Errorf("worknode %s MCP %s requires Gateway enforcement for its tool scope", worknode.ID, raw)
			}
		}
	}
	return nil
}

func configuredGatewayMCP(selection *artifactruntime.Selection, raw string, serverNamesByID map[string]map[string]struct{}) bool {
	if selection == nil {
		return false
	}
	for _, binding := range selection.Artifacts {
		if binding.Kind != "mcp" || !mcpRefMatchesBinding(raw, binding.ID, serverNamesByID[binding.ID]) {
			continue
		}
		if _, err := uuid.Parse(binding.ID); err == nil {
			return true
		}
	}
	return false
}

func intersectAllowedTools(taskTools, flowUnion []string) []string {
	flowSet := make(map[string]struct{}, len(flowUnion))
	for _, tool := range flowUnion {
		flowSet[tool] = struct{}{}
	}
	narrowed := make([]string, 0, len(taskTools))
	seen := make(map[string]struct{}, len(taskTools))
	for _, tool := range taskTools {
		if _, ok := flowSet[tool]; !ok {
			continue
		}
		if _, dup := seen[tool]; dup {
			continue
		}
		seen[tool] = struct{}{}
		narrowed = append(narrowed, tool)
	}
	sort.Strings(narrowed)
	return narrowed
}

func mcpRefMatchesBinding(raw, bindingID string, serverNames map[string]struct{}) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "mcp/")
	name, _, _ := strings.Cut(trimmed, "@")
	if name == bindingID {
		return true
	}
	_, ok := serverNames[name]
	return ok
}
