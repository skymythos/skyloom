package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot/larkbot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type AgentLarkBotSource interface {
	LoadUsableLarkBotConnection(ctx context.Context, workspaceID, agentID, connectionID string) (autopilot.IMConnection, error)
	DecryptIMCredentials(ctx context.Context, conn autopilot.IMConnection) (map[string]string, error)
}

func NewAgentLarkBotAuthority(src AgentLarkBotSource) AgentLarkBotAuthority {
	if src == nil {
		return nil
	}
	return larkbot.NewResolver(func(ctx context.Context, workspaceID, agentID, connectionID string) (larkbot.Connection, map[string]string, error) {
		conn, err := src.LoadUsableLarkBotConnection(ctx, workspaceID, agentID, connectionID)
		if err != nil {
			return larkbot.Connection{}, nil, err
		}
		creds, err := src.DecryptIMCredentials(ctx, conn)
		if err != nil {
			return larkbot.Connection{}, nil, err
		}
		return larkbot.Connection{
			ID: conn.ID, WorkspaceID: conn.WorkspaceID, AgentID: conn.AgentID,
			Provider: conn.Provider, AppID: conn.AppID, ExternalScope: conn.ExternalScope, Revision: conn.Revision,
		}, creds, nil
	})
}

type AgentLarkBotAuthority interface {
	ResolveAgentLarkBotGrant(ctx context.Context, workspaceID, agentID, connectionID string, issueToken bool) (larkbot.Grant, error)
}

func serveBuiltinLarkAgentBot(w http.ResponseWriter, r *http.Request, cfg BuiltinMCPLarkConfig, policy assetlibrary.BuiltinMCPPolicy, req api.BuiltinLarkRequest, agentID, connID, boundChatID string) {
	if cfg.AgentBot == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	entEnabled := true
	if cfg.Enterprise != nil {
		if ok, err := cfg.Enterprise.LarkMCPEnabled(r.Context()); err == nil {
			entEnabled = ok
		}
	}
	enabled := entEnabled && (policy.Revision == 0 || policy.Enabled)
	grant := api.BuiltinLarkGrant{
		Enabled:             enabled,
		IdentityMode:        api.LarkIdentityBot,
		AllowedTools:        slices.Clone(policy.AllowedTools),
		DeniedTools:         slices.Clone(policy.DeniedTools),
		WorkspaceID:         req.WorkspaceID,
		OwnerUserID:         req.OwnerUserID,
		BoundExternalChatID: boundChatID,
		Caller:              req.Caller,
	}
	if req.ManagedCall != nil {
		allowed, mStatus, mErr := checkManagedCallApproval(r.Context(), policy, *req.ManagedCall, cfg.Approvals)
		if mErr != nil {
			http.Error(w, "unavailable", mStatus)
			return
		}
		grant.ManagedCallAllowed = allowed
	}
	if enabled {
		status, err := populateAgentBotGrant(r.Context(), cfg, req, agentID, connID, boundChatID, &grant)
		if err != nil {
			http.Error(w, "unavailable", status)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(grant)
}

func populateAgentBotGrant(ctx context.Context, cfg BuiltinMCPLarkConfig, req api.BuiltinLarkRequest, agentID, connID, boundChatID string, grant *api.BuiltinLarkGrant) (int, error) {
	botGrant, err := cfg.AgentBot.ResolveAgentLarkBotGrant(ctx, req.WorkspaceID, agentID, connID, req.Mode == api.LarkModeCall)
	if err != nil {
		return http.StatusForbidden, err
	}
	grant.Provider = botGrant.Provider
	grant.AppID = botGrant.AppID
	grant.ExternalTenantID = botGrant.ExternalScope
	grant.AppTenantScopes = slices.Clone(botGrant.AppTenantScopes)
	grant.AppScopesIntrospected = botGrant.ScopesIntrospected
	grant.AuthorizationGuidance = agentBotPermissionGuidance(botGrant.Provider, botGrant.AppID)
	populateFileBridge(ctx, grant, cfg, req)
	if req.Mode == api.LarkModeCall {
		grant.TenantAccessToken = botGrant.TenantAccessToken
		logAgentBotToolCallGrant(ctx, req, agentID, botGrant, boundChatID)
	}
	return http.StatusOK, nil
}

func agentBotPermissionGuidance(provider, appID string) string {
	platform := "飞书开放平台"
	if strings.EqualFold(provider, "lark") {
		platform = "Lark 开放平台"
	}
	if strings.TrimSpace(appID) != "" {
		return fmt.Sprintf("请前往%s，在该数字员工绑定的自建应用（%s）『权限管理』中开通所需的应用身份权限并发布版本；若访问具体文档、多维表格、知识库或日历，请将该机器人添加为对应资源的协作者。", platform, appID)
	}
	return fmt.Sprintf("请前往%s，在该数字员工绑定的自建应用『权限管理』中开通所需的应用身份权限并发布版本，并将该机器人添加为目标资源的协作者。", platform)
}

func logAgentBotToolCallGrant(ctx context.Context, req api.BuiltinLarkRequest, agentID string, botGrant larkbot.Grant, boundChatID string) {
	attrs := []any{
		"workspace_id", req.WorkspaceID,
		"agent_id", agentID,
		"im_connection_id", botGrant.ConnectionID,
		"bot_app_id", botGrant.AppID,
		"provider", botGrant.Provider,
		"bound_chat_id", boundChatID,
		"tool_name", req.ToolName,
		"owner_user_id", req.OwnerUserID,
	}
	if req.Caller != nil {
		attrs = append(attrs,
			"caller_actor_user_id", req.Caller.ActorUserID,
			"caller_external_open_id", req.Caller.ExternalOpenID,
			"caller_external_union_id", req.Caller.ExternalUnionID,
			"caller_trigger_mode", req.Caller.TriggerMode,
			"caller_schedule_id", req.Caller.ScheduleID,
			"caller_schedule_run_id", req.Caller.ScheduleRunID,
			"caller_proposer_user_id", req.Caller.ProposerUserID,
		)
	}
	slog.InfoContext(ctx, "lark_mcp.bot_tool_call_grant", attrs...)
}
