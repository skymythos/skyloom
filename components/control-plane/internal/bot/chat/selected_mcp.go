package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	"strings"
)

type mcpSelectionError struct {
	cause   error
	message string
}

func (e mcpSelectionError) Error() string { return e.message }
func (e mcpSelectionError) Unwrap() error { return e.cause }

func (w *Worker) failMCPSelection(ctx context.Context, lease Lease, err error) error {
	message := "外置 MCP 配置加载失败，请检查已选 MCP 连接、环境凭据及权限后重试。"
	var detail mcpSelectionError
	if errors.As(err, &detail) && strings.TrimSpace(detail.message) != "" {
		message = detail.message
	}
	return w.failWithMessage(ctx, lease, "mcp_selection_unavailable", message, agentruntime.RuntimePresentation{FailureStage: "mcp_setup", FailureReason: "mcp_selection_unavailable", FailureMessage: message})
}

type SelectedMCPResolver interface {
	ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error)
}

func (a *Application) SetMCPResolver(resolver SelectedMCPResolver) error {
	if a == nil || resolver == nil {
		return ErrInvalid
	}
	a.selectedMCP = resolver
	return nil
}

func (a *Application) ResolveSelectedMCP(ctx context.Context, p iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection) ([]native.MCPServer, error) {
	if selection == nil {
		return nil, nil
	}
	if !p.CanAccessWorkspace(workspaceID) || p.SubjectID == "" {
		return nil, ErrForbidden
	}
	if a.selectedMCP == nil {
		return nil, ErrCapabilityUnavailable
	}
	return a.selectedMCP.ResolveSelectedMCP(ctx, p, workspaceID, useID, selection)
}

func cloneMCPSelection(selection *artifactruntime.Selection) *artifactruntime.Selection {
	if selection == nil {
		return nil
	}
	copy := *selection
	copy.Artifacts = append([]artifactruntime.Binding(nil), selection.Artifacts...)
	return &copy
}

func mergeConversationMCPSelection(priorTurns []Turn, current *artifactruntime.Selection) *artifactruntime.Selection {
	envID := ""
	var merged []artifactruntime.Binding
	indexByID := make(map[string]int)
	addSelection := func(sel *artifactruntime.Selection) {
		if sel == nil {
			return
		}
		if trimmed := strings.TrimSpace(sel.EnvironmentID); trimmed != "" {
			envID = trimmed
		}
		for _, artifact := range sel.Artifacts {
			if idx, ok := indexByID[artifact.ID]; ok {
				merged[idx] = artifact
				continue
			}
			indexByID[artifact.ID] = len(merged)
			merged = append(merged, artifact)
		}
	}
	for _, turn := range priorTurns {
		addSelection(turn.MCPSelection)
	}
	if len(merged) == 0 && envID == "" {
		return current
	}
	addSelection(current)
	return &artifactruntime.Selection{
		EnvironmentID: envID,
		Artifacts:     merged,
	}
}

func turnsBeforeID(turns []Turn, turnID string) []Turn {
	for idx := range turns {
		if turns[idx].ID == turnID {
			return turns[:idx]
		}
	}
	return nil
}

func sameMCPSelection(a, b *artifactruntime.Selection) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func (w *Worker) selectedMCPServers(ctx context.Context, p iam.Principal, turn Turn) ([]native.MCPServer, error) {
	if turn.MCPSelection == nil {
		return nil, nil
	}
	if w.config.SelectedMCP == nil {
		return nil, ErrCapabilityUnavailable
	}
	servers, err := w.config.SelectedMCP.ResolveSelectedMCP(ctx, p, turn.WorkspaceID, turn.ID, turn.MCPSelection)
	if err != nil {
		return nil, err
	}
	for _, server := range servers {
		label := strings.TrimSpace(server.CapabilityName)
		if label == "" {
			label = strings.TrimSpace(server.Name)
		}
		if label == "" {
			label = "未命名 MCP"
		}
		if server.Type == "stdio" {
			if server.URL != "" || len(server.Headers) != 0 || mcpstdio.Validate(mcpstdio.Server{Command: server.Command, Args: server.Args, Env: server.Env}) != nil {
				return nil, mcpSelectionError{cause: ErrCapabilityUnavailable, message: fmt.Sprintf("外置 MCP「%s」的本地命令配置未通过安全校验，请检查 MCP 配置后重试。", label)}
			}
			continue
		}
		if _, err = w.config.MCPPolicy.Check(server.URL); err != nil {
			return nil, mcpSelectionError{cause: ErrCapabilityUnavailable, message: fmt.Sprintf("外置 MCP「%s」的服务地址未通过安全策略校验，请检查 MCP 连接地址后重试。", label)}
		}
	}
	return servers, nil
}
