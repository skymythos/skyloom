package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
)

const (
	skybotCapabilitySearchTool    = "skybot_capability_search__v1"
	skybotCapabilityInstallTool   = "skybot_capability_install__v1"
	skybotCapabilityUninstallTool = "skybot_capability_uninstall__v1"

	skybotCapabilityConfirmWindow = 15 * time.Minute

	skybotCapabilityPromptGuidance = "\n安装、搜索或卸载用户级 SkyBot Skill/MCP 时，使用 skybot_capability_search__v1、skybot_capability_install__v1、skybot_capability_uninstall__v1。安装或卸载会自动触发持久确认卡并在新会话生效；对 status=auth_required 的 MCP，严禁在对话中索要密钥或 Token，必须直接引导用户打开返回结果中的 connectorAuthUrl 完成授权。"
)

type skybotCapabilityManager interface {
	List(ctx context.Context, principal iam.Principal, workspaceID string) (skybotcapabilities.Snapshot, error)
	Search(ctx context.Context, principal iam.Principal, workspaceID, query, kind string) ([]skybotcapabilities.SearchMatch, error)
	Install(ctx context.Context, principal iam.Principal, request skybotcapabilities.InstallRequest) (skybotcapabilities.Snapshot, error)
	Uninstall(ctx context.Context, principal iam.Principal, kind, capabilityID, workspaceID string) (skybotcapabilities.Snapshot, error)
}

func skybotCapabilityToolDefinitions() []agentruntime.RuntimeToolDefinition {
	defs := []agentruntime.RuntimeToolDefinition{
		{
			Name:        "skybot_capability_search",
			Kind:        agentruntime.RuntimeToolQuery,
			Description: "Search Capabilities Skills/MCPs available to the current user and inspect which ones are already installed in their SkyBot.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","maxLength":256},"kind":{"type":"string","enum":["skill","mcp",""]}},"additionalProperties":false}`),
			Timeout:     60 * time.Second,
		},
		{
			Name:        "skybot_capability_install",
			Kind:        agentruntime.RuntimeToolCommand,
			Interaction: agentruntime.RuntimeInteractionUserQuestion,
			Description: "Install a Capabilities Skill or MCP into the current user's personal SkyBot (auto-synced across all CLIs and available in new sessions). Shows a confirmation card first.",
			InputSchema: json.RawMessage(`{"type":"object","required":["kind","id"],"properties":{"kind":{"type":"string","enum":["skill","mcp"]},"id":{"type":"string","minLength":1,"maxLength":256}},"additionalProperties":false}`),
			Timeout:     time.Hour,
		},
		{
			Name:        "skybot_capability_uninstall",
			Kind:        agentruntime.RuntimeToolCommand,
			Interaction: agentruntime.RuntimeInteractionUserQuestion,
			Description: "Uninstall an installed Skill or MCP from the current user's personal SkyBot. Shows a confirmation card first.",
			InputSchema: json.RawMessage(`{"type":"object","required":["kind","id"],"properties":{"kind":{"type":"string","enum":["skill","mcp"]},"id":{"type":"string","minLength":1,"maxLength":256}},"additionalProperties":false}`),
			Timeout:     time.Hour,
		},
	}
	for i := range defs {
		defs[i].Version = "v1"
		defs[i].Scope = agentruntime.RuntimeToolScopeIdentity
		defs[i].OutputSchema = json.RawMessage(`{"type":"object"}`)
		defs[i].MaxOutputBytes = 1 << 20
	}
	return defs
}

func (s *nativePlatformOperationSession) executeSkybotCapabilityTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if s.capabilities == nil {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	principal, err := s.authorizedPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	switch call.Name {
	case skybotCapabilitySearchTool:
		return s.searchSkybotCapabilities(ctx, principal, call.Arguments)
	case skybotCapabilityInstallTool:
		return s.installSkybotCapability(ctx, principal, call)
	case skybotCapabilityUninstallTool:
		return s.uninstallSkybotCapability(ctx, call)
	default:
		return nil, agentruntime.ErrRuntimeToolInvocation
	}
}

func (s *nativePlatformOperationSession) searchSkybotCapabilities(ctx context.Context, principal iam.Principal, raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Query string `json:"query"`
		Kind  string `json:"kind"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	matches, err := s.capabilities.Search(ctx, principal, s.platform.workspaceID, input.Query, input.Kind)
	if err != nil {
		return nil, mapSkybotCapabilityError(err)
	}
	snapshot, err := s.capabilities.List(ctx, principal, s.platform.workspaceID)
	if err != nil {
		return nil, mapSkybotCapabilityError(err)
	}
	return json.Marshal(map[string]any{
		"matches":    matches,
		"revision":   snapshot.Revision,
		"syncStatus": snapshot.SyncStatus,
	})
}

func (s *nativePlatformOperationSession) installSkybotCapability(ctx context.Context, principal iam.Principal, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var input struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(call.Arguments, &input) != nil || strings.TrimSpace(input.ID) == "" || (input.Kind != skybotcapabilities.KindSkill && input.Kind != skybotcapabilities.KindMCP) {
		return nil, workspaceagent.ErrInvalid
	}
	match, err := s.findVisibleCandidate(ctx, principal, input.Kind, input.ID)
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("确认将 %s「%s」(%s) 安装到你的 SkyBot（自动同步到全部 CLI，并在后续对话生效）？", strings.ToUpper(input.Kind), match.DisplayName, input.ID)
	approved, err := s.confirmSkybotAction(ctx, call, "skybot-capability-install:"+s.epoch+":"+input.Kind+":"+input.ID, summary)
	if err != nil {
		return nil, err
	}
	if !approved {
		return json.RawMessage(`{"status":"cancelled","reason":"用户已取消安装，未执行变更。"}`), nil
	}
	principal, err = s.authorizedPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := s.capabilities.Install(ctx, principal, skybotcapabilities.InstallRequest{
		Kind: input.Kind, ID: input.ID, WorkspaceID: s.platform.workspaceID,
	})
	if err != nil {
		return nil, mapSkybotCapabilityError(err)
	}
	return marshalSkybotMutationResult("installed", input.Kind, input.ID, s.platform.workspaceID, snapshot)
}

func (s *nativePlatformOperationSession) uninstallSkybotCapability(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var input struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(call.Arguments, &input) != nil || strings.TrimSpace(input.ID) == "" || (input.Kind != skybotcapabilities.KindSkill && input.Kind != skybotcapabilities.KindMCP) {
		return nil, workspaceagent.ErrInvalid
	}
	summary := fmt.Sprintf("确认从你的 SkyBot 卸载 %s (%s)？卸载后云电脑中对应配置与目录将在同步后清理。", strings.ToUpper(input.Kind), input.ID)
	approved, err := s.confirmSkybotAction(ctx, call, "skybot-capability-uninstall:"+s.epoch+":"+input.Kind+":"+input.ID, summary)
	if err != nil {
		return nil, err
	}
	if !approved {
		return json.RawMessage(`{"status":"cancelled","reason":"用户已取消卸载，未执行变更。"}`), nil
	}
	principal, err := s.authorizedPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := s.capabilities.Uninstall(ctx, principal, input.Kind, input.ID, s.platform.workspaceID)
	if err != nil {
		return nil, mapSkybotCapabilityError(err)
	}
	return marshalSkybotMutationResult("uninstalled", input.Kind, input.ID, s.platform.workspaceID, snapshot)
}

func (s *nativePlatformOperationSession) confirmSkybotAction(ctx context.Context, call agentruntime.RuntimeToolCall, key, summary string) (bool, error) {
	confirmCtx, cancel := context.WithTimeout(ctx, skybotCapabilityConfirmWindow)
	defer cancel()
	return workspaceagent.ConfirmRuntimeOperation(confirmCtx, s.askUser, call, key, summary)
}

func (s *nativePlatformOperationSession) findVisibleCandidate(ctx context.Context, principal iam.Principal, kind, id string) (skybotcapabilities.SearchMatch, error) {
	matches, err := s.capabilities.Search(ctx, principal, s.platform.workspaceID, id, kind)
	if err != nil {
		return skybotcapabilities.SearchMatch{}, mapSkybotCapabilityError(err)
	}
	for _, match := range matches {
		if match.ID == id && match.Kind == kind {
			return match, nil
		}
	}
	return skybotcapabilities.SearchMatch{}, workspaceagent.ErrNotFound
}

func marshalSkybotMutationResult(action, kind, id, workspaceID string, snapshot skybotcapabilities.Snapshot) (json.RawMessage, error) {
	payload := map[string]any{
		"status":     action,
		"kind":       kind,
		"id":         id,
		"revision":   snapshot.Revision,
		"syncStatus": snapshot.SyncStatus,
	}
	if snapshot.SyncError != "" {
		payload["syncError"] = snapshot.SyncError
	}
	for _, item := range snapshot.Items {
		if item.Kind != kind || item.ID != id {
			continue
		}
		payload["item"] = item
		if item.Status == skybotcapabilities.StatusAuthRequired {
			payload["authorizationRequired"] = true
			payload["connectorAuthUrl"] = "/connectors?connector=" + url.QueryEscape(id)
			if strings.TrimSpace(workspaceID) != "" {
				payload["connectorAuthUrl"] = "/w/" + url.PathEscape(workspaceID) + "/connectors?connector=" + url.QueryEscape(id)
			}
		}
		break
	}
	return json.Marshal(payload)
}

func mapSkybotCapabilityError(err error) error {
	switch {
	case errors.Is(err, skybotcapabilities.ErrInvalid):
		return workspaceagent.ErrInvalid
	case errors.Is(err, skybotcapabilities.ErrForbidden):
		return workspaceagent.ErrForbidden
	case errors.Is(err, skybotcapabilities.ErrNotFound):
		return workspaceagent.ErrNotFound
	case errors.Is(err, skybotcapabilities.ErrReservedSkill):
		return workspaceagent.ErrConflict
	default:
		return workspaceagent.ErrCapabilityUnavailable
	}
}
