package workspaceagent

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runtimecatalog "github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func (w *Worker) developmentLocalConnectorTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string) {
	if w == nil || w.config.LocalConnector == nil {
		return nil, ""
	}
	var conv api.Conversation
	conv.ID = turn.ConversationID
	conv.WorkspaceID = turn.WorkspaceID
	conv.UserID = principal.SubjectID
	if w.config.Repository != nil {
		if detail, err := w.config.Repository.GetConversation(ctx, principal.SubjectID, turn.WorkspaceID, turn.ConversationID); err == nil {
			conv.ProjectID = detail.Conversation.ProjectID
			conv.Repositories = detail.Conversation.Repositories
			conv.LocalDirectories = detail.Conversation.LocalDirectories
			conv.RuntimeID = detail.Conversation.RuntimeID
		}
	}
	run := native.RunRequest{
		WorkspaceID:    turn.WorkspaceID,
		ConversationID: turn.ConversationID,
		TurnID:         turn.ID,
		RuntimeID:      conv.RuntimeID,
	}
	return w.localConnectorCapabilities(ctx, principal, run, turn, conv)
}

func matchWorkspaceDir(dispatched []localconnector.DispatchedDirectory, targets []api.LocalDirectoryBinding, requestedWS, requestedPath string) (localconnector.DispatchedDirectory, string, error) {
	wsTrimmed := strings.TrimSpace(requestedWS)
	if wsTrimmed == "" {
		if matched, rel, ok := splitAbsoluteWorkspacePath(dispatched, requestedPath); ok {
			return matched, rel, nil
		}
		if len(targets) > 0 {
			if found, ok := findDispatchedByBinding(dispatched, targets[0]); ok {
				return found, requestedPath, nil
			}
		}
		return dispatched[0], requestedPath, nil
	}
	if found, ok := findDispatchedBySelector(dispatched, wsTrimmed); ok {
		return found, requestedPath, nil
	}
	if matched, rel, ok := splitAbsoluteWorkspacePath(dispatched, wsTrimmed); ok {
		if strings.TrimSpace(requestedPath) != "" && requestedPath != "." {
			rel = requestedPath
		}
		return matched, rel, nil
	}
	return localconnector.DispatchedDirectory{}, "", fmt.Errorf("指定的 directoryId 不在用户已授权的本机目录列表中，请先调用 local_connector_workspaces__v1 查看可用目录: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
}

func findDispatchedByBinding(dispatched []localconnector.DispatchedDirectory, binding api.LocalDirectoryBinding) (localconnector.DispatchedDirectory, bool) {
	key := normalizeLocalDirectoryKey(binding.Path)
	for _, d := range dispatched {
		if (binding.ID != "" && d.ID == binding.ID) || normalizeLocalDirectoryKey(d.Path) == key {
			return d, true
		}
	}
	return localconnector.DispatchedDirectory{}, false
}

func findDispatchedBySelector(dispatched []localconnector.DispatchedDirectory, selector string) (localconnector.DispatchedDirectory, bool) {
	norm := normalizeLocalDirectoryKey(selector)
	for _, d := range dispatched {
		if d.ID == selector || normalizeLocalDirectoryKey(d.Path) == norm {
			return d, true
		}
	}
	var labelMatches []localconnector.DispatchedDirectory
	for _, d := range dispatched {
		if strings.EqualFold(d.Label, selector) {
			labelMatches = append(labelMatches, d)
		}
	}
	if len(labelMatches) == 1 {
		return labelMatches[0], true
	}
	return localconnector.DispatchedDirectory{}, false
}

func splitAbsoluteWorkspacePath(dispatched []localconnector.DispatchedDirectory, rawPath string) (localconnector.DispatchedDirectory, string, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	if norm == "" {
		return localconnector.DispatchedDirectory{}, "", false
	}
	normLower := strings.TrimRight(strings.ToLower(norm), "/")
	for _, d := range dispatched {
		rootNorm := strings.TrimRight(strings.ReplaceAll(d.Path, "\\", "/"), "/")
		rootLower := strings.ToLower(rootNorm)
		if normLower == rootLower {
			return d, ".", true
		}
		if !strings.HasPrefix(normLower, rootLower+"/") {
			continue
		}
		rel := strings.TrimLeft(norm[len(rootNorm):], "/")
		if rel == "" {
			rel = "."
		}
		return d, rel, true
	}
	return localconnector.DispatchedDirectory{}, "", false
}

func sanitizeRelativeWorkspacePath(raw string, allowDot bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "." {
		if allowDot {
			return ".", nil
		}
		return "", ErrInvalid
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(norm, "/") || strings.ContainsAny(norm, "\x00\r\n") {
		return "", fmt.Errorf("path 必须是授权工程目录内的相对路径或位于已授权目录前缀内: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	return cleanRelativeWorkspacePath(norm, allowDot)
}

func cleanRelativeWorkspacePath(norm string, allowDot bool) (string, error) {
	if slices.Contains(strings.Split(norm, "/"), "..") {
		return "", fmt.Errorf("path 不允许包含 .. 越界路径: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	cleaned := path.Clean(norm)
	if cleaned == "." && !allowDot {
		return "", ErrInvalid
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ErrInvalid
	}
	return cleaned, nil
}

func truncateLocalOutput(value string) string {
	if len(value) <= localConnectorMaxOutputChars {
		return value
	}
	return truncateUTF8(value, localConnectorMaxOutputChars) + "\n... [output truncated]"
}

func formatLocalConnectorPrompt(lcCtx localConnectorTurnContext, runtimeID string) string {
	var b strings.Builder
	b.WriteString("\n[轻量云电脑 + 本机 local-connector 单源协同环境]\n")
	b.WriteString("当前运行在轻量云电脑（Companion）模式：云端 1C2G Sandbox 只做思考与编排大脑，用户的所有源码、交付报告/文档/脚本以及待验证的本地服务与浏览器都在用户本机电脑上。\n")
	b.WriteString("请直接通过 local_connector_* 工具读取本机源码、将新产出的报告与代码写回本机授权目录（或默认工作目录），并通过 local_connector_browser 工具（先 observe 获取 @sN:e1 快照再按 ref 操作，可用 tabs 列出并按 targetId 定向操作后台标签页）操控用户本机 Chrome，不要向云端容器临时目录写入交付产物。\n")
	b.WriteString("严禁在云端容器 Shell 中直接查找 /Users/... 等本机绝对路径，也不要在已有授权目录时向用户反问目录路径。\n")
	appendLocalConnectorStatusLines(&b, lcCtx)
	appendLocalConnectorToolGuidance(&b, runtimeID)
	return b.String()
}

func appendLocalConnectorStatusLines(b *strings.Builder, lcCtx localConnectorTurnContext) {
	status := lcCtx.status
	if status.DeviceName != "" {
		b.WriteString("已配对本机设备: " + status.DeviceName)
		if status.OS != "" {
			b.WriteString(" (" + status.OS + "/" + status.Arch + ")")
		}
		b.WriteString("\n")
	}
	b.WriteString("连接器状态: " + status.State + "\n")
	appendLocalConnectorTargets(b, lcCtx)
	if len(status.DispatchedDirectories) > 0 {
		b.WriteString("全部已授权本机目录:\n")
		for _, dir := range status.DispatchedDirectories {
			appendDirectoryLine(b, dir.ID, dir.Path, dir.Branch)
		}
	} else if status.State == localconnector.StateOnline {
		b.WriteString("当前设备在线，但尚未授权任何本机工程目录；如需查看代码，请引导用户在左下角选择或授权本机目录。\n")
	}
	switch status.State {
	case localconnector.StateOffline:
		b.WriteString("注意：本机连接器当前离线，无法读写本机源码，请提示唤醒本机客户端；其中 local_connector_exec__v1 支持进入排队等待并在设备上线后自动派发，但不得编造文件或执行结果。\n")
	case localconnector.StateUnpaired:
		b.WriteString("注意：用户尚未配对本机 local-connector；如用户需要操作本机目录，请引导其先在左下角完成配对并授权目录。\n")
	}
}

func appendLocalConnectorTargets(b *strings.Builder, lcCtx localConnectorTurnContext) {
	if len(lcCtx.targets) == 0 {
		return
	}
	label := "当前默认本机工程目录（未显式指定 directoryId 时优先使用首项）:\n"
	if lcCtx.explicitlyBound {
		label = "当前会话/项目显式绑定的本机工程目录:\n"
	}
	b.WriteString(label)
	for _, dir := range lcCtx.targets {
		appendDirectoryLine(b, dir.ID, dir.Path, dir.Branch)
	}
}

func appendDirectoryLine(b *strings.Builder, id, dirPath, branch string) {
	b.WriteString("- id=" + id + " path=" + dirPath)
	if branch != "" {
		b.WriteString(" branch=" + branch)
	}
	b.WriteString("\n")
}

func appendLocalConnectorToolGuidance(b *strings.Builder, runtimeID string) {
	if runtimecatalog.UsesPrefixedMCPToolNames(runtimeID) {
		b.WriteString("访问本机工程目录与本机浏览器时，请直接调用完整工具名：mcp_skymythos-platform_local_connector_workspaces__v1、mcp_skymythos-platform_local_connector_list_files__v1、mcp_skymythos-platform_local_connector_read_file__v1、mcp_skymythos-platform_local_connector_search_text__v1、mcp_skymythos-platform_local_connector_git_status__v1、mcp_skymythos-platform_local_connector_git_diff__v1；非只读/非主协调轮次可调用 mcp_skymythos-platform_local_connector_write_file__v1、mcp_skymythos-platform-interaction_local_connector_exec__v1 与 mcp_skymythos-platform_local_connector_browser__v1。")
		return
	}
	b.WriteString("访问本机工程目录与本机浏览器时，请直接调用 local_connector_workspaces__v1、local_connector_list_files__v1、local_connector_read_file__v1、local_connector_search_text__v1、local_connector_git_status__v1、local_connector_git_diff__v1（非只读/非主协调轮次可调用 local_connector_write_file__v1、local_connector_exec__v1 与 local_connector_browser__v1）。")
}
