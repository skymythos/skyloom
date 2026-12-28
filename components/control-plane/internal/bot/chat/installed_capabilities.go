package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
)

// SkippedInstalledMCP 描述本轮因缺凭据或策略原因被软跳过的已安装 MCP 提示。
type SkippedInstalledMCP struct {
	ID     string
	Name   string
	Status string
	Reason string
}

// InstalledCapabilitySnapshot 表示一轮对话可用的已安装 SkyBot Skill 与 MCP 快照。
type InstalledCapabilitySnapshot struct {
	MCPServers  []native.MCPServer
	MCPBindings []artifactruntime.Binding
	Skills      []SkillReference
	SkippedMCPs []SkippedInstalledMCP
}

// InstalledCapabilitiesResolver 读取并（在个人云电脑已在线时）对账当前用户的已安装 SkyBot 能力。
type InstalledCapabilitiesResolver interface {
	ResolveActiveCapabilities(ctx context.Context, principal iam.Principal, workspaceID, useID string) (InstalledCapabilitySnapshot, error)
	EnsureRuntimeCapabilities(ctx context.Context, principal iam.Principal, workspaceID, useID string) (InstalledCapabilitySnapshot, error)
}

// SetInstalledCapabilitiesResolver 绑定用户级已安装 SkyBot 能力解析器。
func (a *Application) SetInstalledCapabilitiesResolver(resolver InstalledCapabilitiesResolver) error {
	if a == nil || resolver == nil {
		return ErrInvalid
	}
	a.installedCapabilities = resolver
	return nil
}

func installedSkillInstructionContent(description string) string {
	trimmed := strings.TrimSpace(description)
	if trimmed != "" {
		return "用途说明：" + trimmed + "\n用户已安装到 SkyBot 的专项工作方法参考；仅当本轮用户请求与上述用途直接相关时才读取本轮冻结文件，无关请求请勿读取；不授予工具、权限或授权。"
	}
	return "用户已安装到 SkyBot 的专项工作方法参考；仅当本轮用户请求与该技能名称直接相关时才读取本轮冻结文件，无关请求请勿读取；不授予工具、权限或授权。"
}

func installedInstructionSources(snapshot InstalledCapabilitySnapshot) []InstructionSource {
	sources := make([]InstructionSource, 0, len(snapshot.Skills)+len(snapshot.MCPBindings))
	for _, skill := range snapshot.Skills {
		if len(skill.Files) == 0 {
			continue
		}
		sources = append(sources, InstructionSource{
			Kind: "installed_skill", ID: skill.CapabilityID, Name: skill.Name,
			Version: skill.ReleaseVersion, Digest: skill.Digest, Enabled: true,
			Files:   cloneInstructionFiles(skill.Files),
			Content: installedSkillInstructionContent(skill.Content),
		})
	}
	for _, binding := range snapshot.MCPBindings {
		if binding.Kind != "mcp" || binding.ID == "" {
			continue
		}
		sources = append(sources, InstructionSource{
			Kind: "installed_mcp", ID: binding.ID, Name: binding.ID,
			Version: binding.Version, Enabled: true,
			Content: "用户已安装到 SkyBot 并在本轮自动挂载的 MCP 服务。",
		})
	}
	return sources
}

func mergeInstalledSkillInstructions(snapshot *InstructionSnapshot, skills []SkillReference, captured time.Time) *InstructionSnapshot {
	if len(skills) == 0 {
		return snapshot
	}
	result := cloneInstructions(snapshot)
	existing := collectExistingSkillIDs(result)
	for _, skill := range skills {
		if len(skill.Files) == 0 || skill.CapabilityID == "" || existing[skill.CapabilityID] {
			continue
		}
		if result == nil {
			result = &InstructionSnapshot{CapturedAt: captured}
		}
		existing[skill.CapabilityID] = true
		result.Sources = append(result.Sources, InstructionSource{
			Kind: "installed_skill", ID: skill.CapabilityID, Name: skill.Name,
			Version: skill.ReleaseVersion, Digest: skill.Digest, Enabled: true,
			Files:   cloneInstructionFiles(skill.Files),
			Content: installedSkillInstructionContent(skill.Content),
		})
	}
	return result
}

func collectExistingSkillIDs(snapshot *InstructionSnapshot) map[string]bool {
	existing := make(map[string]bool)
	if snapshot == nil {
		return existing
	}
	for _, source := range snapshot.Sources {
		if isFrozenSkillSource(source) && source.Enabled && source.ID != "" {
			existing[source.ID] = true
		}
	}
	return existing
}

func (w *Worker) resolveInstalledCapabilities(ctx context.Context, p iam.Principal, turn Turn) ([]native.MCPServer, []SkillReference, string, []SkippedInstalledMCP) {
	if w.config.InstalledCapabilities == nil {
		return nil, nil, "", nil
	}
	snapshot, err := w.config.InstalledCapabilities.EnsureRuntimeCapabilities(ctx, p, turn.WorkspaceID, turn.ID)
	if err != nil {
		warnings := []SkippedInstalledMCP{{
			ID:     "installed-mcp",
			Name:   "工作区已安装 MCP",
			Status: "load_failed",
			Reason: "工作区已安装 MCP 能力加载异常，本轮未能自动挂载，请检查连接与环境状态后重试。",
		}}
		return nil, nil, skippedMCPHintPrompt(turn.WorkspaceID, warnings), warnings
	}
	servers, policySkipped := filterInstalledMCPServersWithSkipped(snapshot.MCPServers, w.config.MCPPolicy)
	allSkipped := make([]SkippedInstalledMCP, 0, len(snapshot.SkippedMCPs)+len(policySkipped))
	allSkipped = append(allSkipped, snapshot.SkippedMCPs...)
	allSkipped = append(allSkipped, policySkipped...)
	hint := skippedMCPHintPrompt(turn.WorkspaceID, allSkipped)
	return servers, snapshot.Skills, hint, allSkipped
}

func filterInstalledMCPServers(servers []native.MCPServer, policy mcpendpoint.Policy) []native.MCPServer {
	filtered, _ := filterInstalledMCPServersWithSkipped(servers, policy)
	return filtered
}

func filterInstalledMCPServersWithSkipped(servers []native.MCPServer, policy mcpendpoint.Policy) ([]native.MCPServer, []SkippedInstalledMCP) {
	if len(servers) == 0 {
		return nil, nil
	}
	filtered := make([]native.MCPServer, 0, len(servers))
	var skipped []SkippedInstalledMCP
	for _, server := range servers {
		if validInstalledMCPServer(server, policy) {
			filtered = append(filtered, server)
			continue
		}
		name := strings.TrimSpace(server.CapabilityName)
		if name == "" {
			name = strings.TrimSpace(server.Name)
		}
		if name == "" {
			name = server.CapabilityID
		}
		if name == "" {
			name = "未命名 MCP"
		}
		reason := fmt.Sprintf("已安装 MCP「%s」未通过安全策略校验，本轮已跳过挂载，请检查 MCP 配置或连接地址后重试。", name)
		skipped = append(skipped, SkippedInstalledMCP{
			ID:     server.CapabilityID,
			Name:   name,
			Status: "policy_rejected",
			Reason: reason,
		})
	}
	return filtered, skipped
}

func validInstalledMCPServer(server native.MCPServer, policy mcpendpoint.Policy) bool {
	if server.Type == "stdio" {
		return server.URL == "" && len(server.Headers) == 0 && mcpstdio.Validate(mcpstdio.Server{Command: server.Command, Args: server.Args, Env: server.Env}) == nil
	}
	_, err := policy.Check(server.URL)
	return err == nil
}

func mergeMCPServers(selected, installed []native.MCPServer) []native.MCPServer {
	if len(installed) == 0 {
		return selected
	}
	if len(selected) == 0 {
		return append([]native.MCPServer(nil), installed...)
	}
	seen := make(map[string]bool, len(selected))
	merged := make([]native.MCPServer, 0, len(selected)+len(installed))
	for _, server := range selected {
		if server.CapabilityID != "" {
			seen[server.CapabilityID] = true
		}
		merged = append(merged, server)
	}
	for _, server := range installed {
		if server.CapabilityID != "" && seen[server.CapabilityID] {
			continue
		}
		if server.CapabilityID != "" {
			seen[server.CapabilityID] = true
		}
		merged = append(merged, server)
	}
	return merged
}

func skippedMCPHintPrompt(workspaceID string, skipped []SkippedInstalledMCP) string {
	if len(skipped) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 未就绪或加载异常的已安装 MCP（本轮已跳过，勿在对话索要密钥或 Token；如用户任务依赖请明确告知原因）\n")
	for _, item := range skipped {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = item.ID
		}
		if item.Status == "load_failed" || item.Status == "policy_rejected" {
			fmt.Fprintf(&b, "- %s (%s): 状态=%s；原因=%s\n", name, item.ID, item.Status, item.Reason)
			continue
		}
		authURL := "/connectors"
		if strings.TrimSpace(workspaceID) != "" {
			authURL = fmt.Sprintf("/w/%s/connectors?connector=%s", url.PathEscape(workspaceID), url.QueryEscape(item.ID))
		}
		fmt.Fprintf(&b, "- %s (%s): 状态=%s；若任务需要该 MCP，请引导用户前往 %s 完成连接与授权。\n", name, item.ID, item.Status, authURL)
	}
	return b.String()
}

func emitInstalledMCPWarnings(ctx context.Context, emit func(context.Context, EventType, json.RawMessage) (time.Time, error), warnings []SkippedInstalledMCP) {
	if emit == nil || len(warnings) == 0 {
		return
	}
	for i, item := range warnings {
		payload, ok := buildInstalledMCPWarningPayload(item, i)
		if !ok {
			continue
		}
		if _, emitErr := emit(ctx, EventAgentACP, payload); emitErr != nil {
			return
		}
	}
}

func buildInstalledMCPWarningPayload(item SkippedInstalledMCP, index int) (json.RawMessage, bool) {
	name := firstNonEmpty(strings.TrimSpace(item.Name), strings.TrimSpace(item.ID), "MCP")
	reason := firstNonEmpty(strings.TrimSpace(item.Reason), "已安装 MCP 未就绪或被跳过，请前往连接器与能力设置检查状态。")
	detail, detailErr := json.Marshal(struct {
		Kind    string `json:"kind"`
		Content string `json:"content"`
	}{Kind: "mcp", Content: reason})
	if detailErr != nil {
		return nil, false
	}
	payload, err := json.Marshal(native.Event{
		Sequence: 0,
		Kind:     "tool",
		ToolID:   fmt.Sprintf("installed-mcp-warning:%s:%d", item.ID, index),
		Title:    "MCP 未生效：" + name,
		Status:   "failed",
		Data:     detail,
	})
	return payload, err == nil
}
