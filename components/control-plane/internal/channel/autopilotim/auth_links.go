package autopilotim

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (b *Bridge) resolveInboundPrincipal(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, policy GroupInboundPolicyDecision) (context.Context, string, bool, bool, error) {
	if b.identityResolver == nil || !isLarkFamily(conn.Provider) {
		return ctx, imActorID(conn.Provider, ev.SenderExternalID), false, false, nil
	}
	isOpen := policy.AccessMode == "open" && ev.ChatType == imgateway.ChatTypeGroup
	unionID, tenantKey := strings.TrimSpace(ev.SenderUnionID), strings.TrimSpace(ev.SenderTenantKey)
	if receiverTenant := strings.TrimSpace(ev.ReceiverTenantKey); receiverTenant != "" && tenantKey != "" && tenantKey != receiverTenant {
		return ctx, "", false, true, b.sendTextReply(ctx, conn, sender, ev, "当前智能体仅面向本企业工作区成员开放。")
	}
	if unionID == "" || tenantKey == "" {
		return b.handleMissingUnionID(ctx, conn, sender, ev, isOpen)
	}
	return b.resolveLinkedOrOpenPrincipal(ctx, conn, sender, ev, tenantKey, unionID, isOpen)
}

func (b *Bridge) handleMissingUnionID(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, isOpen bool) (context.Context, string, bool, bool, error) {
	if isOpen {
		return ctx, imActorID(conn.Provider, firstNonEmpty(ev.SenderExternalID, "open_guest")), false, false, nil
	}
	return ctx, "", false, true, b.sendTextReply(ctx, conn, sender, ev, "无法识别你的飞书统一身份（union_id），请联系管理员检查飞书应用权限。")
}

func (b *Bridge) resolveLinkedOrOpenPrincipal(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, tenantKey, unionID string, isOpen bool) (context.Context, string, bool, bool, error) {
	p, err := b.identityResolver.ResolvePrincipalByUnionID(ctx, conn.Provider, tenantKey, unionID)
	if err != nil {
		return b.handleUnresolvedUnionPrincipal(ctx, conn, sender, ev, tenantKey, unionID, isOpen, err)
	}
	if !p.CanAccessWorkspace(conn.WorkspaceID) && !isOpen {
		return ctx, "", false, true, b.sendTextReply(ctx, conn, sender, ev, "你尚未加入该托管 Agent 所属的工作区，请联系工作区管理员将你加入工作区后再试。")
	}
	return iam.WithPrincipal(ctx, p), p.SubjectID, true, false, nil
}

func (b *Bridge) handleUnresolvedUnionPrincipal(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, tenantKey, unionID string, isOpen bool, err error) (context.Context, string, bool, bool, error) {
	if isOpen {
		return ctx, "im_member:" + conn.Provider + ":" + tenantKey + ":" + unionID, false, false, nil
	}
	if !errors.Is(err, iam.ErrAuthenticationFailed) {
		b.logger.Warn("autopilot IM resolve union_id failed", "connection_id", conn.ID, "error", err)
		return ctx, "", false, true, b.sendTextReply(ctx, conn, sender, ev, "身份校验服务暂时不可用，请稍后再试。")
	}
	return ctx, "", false, true, b.notifyBindAccountLink(ctx, conn, sender, ev, tenantKey, unionID)
}

func isLarkFamily(provider string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	return p == "feishu" || p == "lark"
}

func (b *Bridge) consoleBaseURL(ctx context.Context) string {
	if b.authNotifier == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(b.authNotifier.ConsoleBaseURL(ctx)), "/")
}

func (b *Bridge) notifyBindAccountLink(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, tenantKey, unionID string) error {
	base := b.consoleBaseURL(ctx)
	var dmText, directFallback string
	if base != "" {
		loginURL := base + "/login"
		profileURL := base + "/account/profile#login-methods"
		dmText = fmt.Sprintf("你尚未完成 SkyMythos 平台账号绑定。请点击以下链接使用飞书登录并授权账号：%s\n若已有平台账号，请前往「个人设置 → 登录方式」完成绑定：%s\n完成后回到机器人重新提问即可。", loginURL, profileURL)
		directFallback = dmText
	} else {
		dmText = "你尚未完成 SkyMythos 平台账号绑定，请登录 SkyMythos 控制台并在「个人设置 → 登录方式」中绑定飞书账号后重试。"
		directFallback = dmText
	}
	groupFallback := "你尚未完成 SkyMythos 平台账号绑定，请先登录 SkyMythos 控制台（个人设置 → 登录方式）完成飞书账号绑定后重试。"
	return b.notifyUserAuthLink(ctx, conn, sender, ev, tenantKey, unionID, dmText, "已通过平台助手向你私聊发送账号授权链接，完成后请重新提问。", directFallback, groupFallback, "bind:"+conn.ID+":"+ev.EventID)
}

func (b *Bridge) notifyMCPAuthLink(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, mcpErr *autopilot.MCPAuthorizationRequiredError) error {
	base := b.consoleBaseURL(ctx)
	path, targetLabel := mcpAuthLinkTarget(conn.Provider, mcpErr)
	var dmText, directFallback string
	if base != "" {
		authURL := base + path
		dmText = fmt.Sprintf("调用该智能体绑定的工具需要先完成你的个人凭据/OAuth 授权，请点击链接完成配置：%s\n授权完成后请回到机器人重新提问。", authURL)
		directFallback = dmText
	} else {
		dmText = fmt.Sprintf("调用该智能体绑定的工具需要先完成你的个人凭据/OAuth 授权，请前往 SkyMythos 控制台「%s」完成对应 MCP 的配置与授权后重试。", targetLabel)
		directFallback = dmText
	}
	groupFallback := fmt.Sprintf("调用该工具前需要你先完成个人凭据授权，请前往 SkyMythos 控制台「%s」完成 MCP 授权后重试。", targetLabel)
	return b.notifyUserAuthLink(ctx, conn, sender, ev, strings.TrimSpace(ev.SenderTenantKey), strings.TrimSpace(ev.SenderUnionID), dmText, "调用该工具前需要你先完成个人凭据授权，已通过平台助手向你私聊发送授权链接，完成后请重新提问。", directFallback, groupFallback, "mcp:"+conn.ID+":"+ev.EventID)
}

func mcpAuthLinkTarget(provider string, mcpErr *autopilot.MCPAuthorizationRequiredError) (string, string) {
	ws := url.PathEscape(mcpErr.WorkspaceID)
	switch strings.ToLower(strings.TrimSpace(mcpErr.AuthType)) {
	case "enterprise_connector":
		if isLarkFamily(provider) {
			connector := url.QueryEscape("enterprise:" + strings.ToLower(strings.TrimSpace(provider)))
			return fmt.Sprintf("/w/%s/connectors?type=enterprise&connector=%s", ws, connector), "连接（企业连接）"
		}
		return fmt.Sprintf("/w/%s/connectors?type=enterprise", ws), "连接（企业连接）"
	case "oauth":
		connector := url.QueryEscape("mcp:" + mcpErr.AssetID)
		return fmt.Sprintf("/w/%s/connectors?connector=%s", ws, connector), "连接"
	default:
		return fmt.Sprintf("/w/%s/personal-environment?mcp=%s", ws, url.PathEscape(mcpErr.AssetID)), "个人环境"
	}
}

func (b *Bridge) notifyUserAuthLink(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, tenantKey, unionID, dmText, dmSentReply, directFallback, groupFallback, dedupKey string) error {
	if b.authNotifier != nil && unionID != "" && tenantKey != "" && isLarkFamily(conn.Provider) {
		if err := b.authNotifier.SendAuthLinkByUnionID(ctx, conn.Provider, tenantKey, unionID, dmText, dedupKey); err == nil {
			return b.sendTextReply(ctx, conn, sender, ev, dmSentReply)
		} else {
			b.logger.Warn("autopilot IM platform bot auth link DM failed", "connection_id", conn.ID, "error", err)
		}
	}
	if ev.ChatType == imgateway.ChatTypeGroup {
		return b.sendTextReply(ctx, conn, sender, ev, groupFallback)
	}
	return b.sendTextReply(ctx, conn, sender, ev, directFallback)
}

func (b *Bridge) notifyOBOAccountAndAuthGuide(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent) error {
	base := b.consoleBaseURL(ctx)
	ws := url.PathEscape(conn.WorkspaceID)
	var dmText, directFallback string
	if base != "" {
		loginURL := base + "/login"
		profileURL := base + "/account/profile#login-methods"
		connectorsURL := fmt.Sprintf("%s/w/%s/connectors?type=enterprise", base, ws)
		dmText = fmt.Sprintf("该智能体绑定了需要个人身份授权的工具（如飞书 MCP）。请先登录并绑定 SkyMythos 平台账号：%s\n已有账号请前往「个人设置 → 登录方式」绑定飞书：%s\n并在「连接（企业连接）」完成个人授权：%s\n完成后回到群里重新提问即可。", loginURL, profileURL, connectorsURL)
		directFallback = dmText
	} else {
		dmText = "该智能体绑定了需要个人身份授权的工具（如飞书 MCP）。请先登录 SkyMythos 控制台，在「个人设置 → 登录方式」绑定飞书账号，并在「连接（企业连接）」完成个人授权后重试。"
		directFallback = dmText
	}
	groupFallback := "该智能体绑定了需要个人授权的工具（如飞书 MCP），请先在 SkyMythos 控制台绑定飞书账号并完成个人 MCP 授权后重试。"
	return b.notifyUserAuthLink(ctx, conn, sender, ev, strings.TrimSpace(ev.SenderTenantKey), strings.TrimSpace(ev.SenderUnionID), dmText, "该智能体绑定了需要个人授权的工具，已通过平台助手私聊发送账号绑定与授权链接，完成后请重新提问。", directFallback, groupFallback, "obo:"+conn.ID+":"+ev.EventID)
}

func (b *Bridge) handleSessionAccessError(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, err error) (bool, error) {
	if mcpAuthErr, ok := errors.AsType[*autopilot.MCPAuthorizationRequiredError](err); ok {
		return true, b.notifyMCPAuthLink(ctx, conn, sender, ev, mcpAuthErr)
	}
	if errors.Is(err, autopilot.ErrBotIMBindingRequired) {
		return true, b.sendTextReply(ctx, conn, sender, ev, "该智能体绑定的飞书 MCP 需要先在控制台为该智能体绑定并启用专属飞书或 Lark 机器人。")
	}
	if errors.Is(err, autopilot.ErrOBOAccountLinkRequired) {
		return true, b.notifyOBOAccountAndAuthGuide(ctx, conn, sender, ev)
	}
	if errors.Is(err, autopilot.ErrForbidden) {
		return true, b.sendForbiddenReply(ctx, conn, sender, ev)
	}
	return false, nil
}
