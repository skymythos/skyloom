package integrations

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	dingtalkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/dingtalk"
	slackplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
	wecomplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/wecom"
)

// BuiltinMCPIMConfig 配置内置 Slack / 钉钉 / 企业微信 MCP 控制面执行端点。
type BuiltinMCPIMConfig struct {
	Assets      *assetlibrary.Service
	Enterprise  enterpriseconnector.Service
	ResolveUser func(ctx context.Context, userID string) (identity.Principal, error)
	Approvals   MCPApprovalConsumer
	Token       string
}

func RegisterBuiltinMCPIM(mux *http.ServeMux, cfg BuiltinMCPIMConfig) {
	if len(cfg.Token) >= 32 {
		mux.Handle("POST "+api.BuiltinEnterpriseIMPath, BuiltinMCPIMHandler(cfg))
	}
}

func BuiltinMCPIMHandler(cfg BuiltinMCPIMConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(cfg.Token) < 32 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+cfg.Token)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serveBuiltinIM(w, r, cfg)
	})
}

func serveBuiltinIM(w http.ResponseWriter, r *http.Request, cfg BuiltinMCPIMConfig) {
	req, ok := decodeBuiltinIMRequest(w, r)
	if !ok {
		return
	}
	if cfg.Assets == nil || cfg.Enterprise == nil || cfg.ResolveUser == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := authorizeBuiltinIMPolicy(r.Context(), cfg, req); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	principal, err := cfg.ResolveUser(r.Context(), strings.TrimSpace(req.OwnerUserID))
	if err != nil || !principal.CanAccessWorkspace(req.WorkspaceID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	out := executeBuiltinIMTool(r.Context(), cfg.Enterprise, principal, req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func decodeBuiltinIMRequest(w http.ResponseWriter, r *http.Request) (api.BuiltinIMRequest, bool) {
	var req api.BuiltinIMRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&req) != nil || dec.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return api.BuiltinIMRequest{}, false
	}
	if req.AssetID != OfficialMCPID(req.Provider) || strings.TrimSpace(req.OwnerUserID) == "" || strings.TrimSpace(req.WorkspaceID) == "" || strings.TrimSpace(req.ToolName) == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return api.BuiltinIMRequest{}, false
	}
	switch req.Provider {
	case "slack", "dingtalk", "wecom":
		return req, true
	default:
		http.Error(w, "invalid provider", http.StatusBadRequest)
		return api.BuiltinIMRequest{}, false
	}
}

func authorizeBuiltinIMPolicy(ctx context.Context, cfg BuiltinMCPIMConfig, req api.BuiltinIMRequest) error {
	policy, err := cfg.Assets.BuiltinMCPToolPolicy(ctx, req.AssetID)
	if err != nil {
		return err
	}
	if policy.Revision > 0 && !policy.Enabled {
		return enterpriseconnector.ErrForbidden
	}
	if req.ManagedCall == nil {
		return nil
	}
	allowed, err := authorizeManagedCall(ctx, policy, *req.ManagedCall, cfg.Approvals)
	if err != nil || !allowed {
		return enterpriseconnector.ErrForbidden
	}
	return nil
}

func executeBuiltinIMTool(ctx context.Context, ent enterpriseconnector.Service, principal identity.Principal, req api.BuiltinIMRequest) api.BuiltinIMResponse {
	switch req.ToolName {
	case api.ToolSlackListFiles, api.ToolDingTalkListWorkspaces, api.ToolWeComListSpaces:
		return execBuiltinIMList(ctx, ent, principal, req)
	case api.ToolSlackReadDocument, api.ToolDingTalkReadDocument, api.ToolWeComReadDocument:
		return execBuiltinIMReadDoc(ctx, ent, principal, req)
	case api.ToolSlackSendDirectMessage, api.ToolDingTalkSendDirectMsg, api.ToolWeComSendDirectMessage:
		return execBuiltinIMSendDM(ctx, ent, principal, req)
	default:
		return api.BuiltinIMResponse{IsError: true, Text: "不支持的工具：" + req.ToolName}
	}
}

func execBuiltinIMList(ctx context.Context, ent enterpriseconnector.Service, principal identity.Principal, req api.BuiltinIMRequest) api.BuiltinIMResponse {
	var args struct {
		ParentID string `json:"parent_id"`
		Cursor   string `json:"cursor"`
	}
	if strings.TrimSpace(req.Arguments) != "" {
		if err := json.Unmarshal([]byte(req.Arguments), &args); err != nil {
			return api.BuiltinIMResponse{IsError: true, Text: "工具参数无效"}
		}
	}
	conn, ok := findActiveEnterpriseConnection(ctx, ent, principal, req.WorkspaceID, req.Provider)
	if !ok {
		return api.BuiltinIMResponse{IsError: true, Text: "尚未完成 " + req.Provider + " 个人文档授权，请前往「连接」页面授权后重试。"}
	}
	tree, err := enterpriseconnector.NewDocumentTreeProvider(ent)
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "文档树服务暂不可用。"}
	}
	page, err := tree.Browse(ctx, conn.ID, req.WorkspaceID, principal.SubjectID, args.ParentID, args.Cursor)
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "读取 " + req.Provider + " 目录失败，请检查授权状态。"}
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "序列化目录结果失败。"}
	}
	return api.BuiltinIMResponse{OK: true, Text: string(encoded)}
}

func execBuiltinIMReadDoc(ctx context.Context, ent enterpriseconnector.Service, principal identity.Principal, req api.BuiltinIMRequest) api.BuiltinIMResponse {
	var args struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(req.Arguments), &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return api.BuiltinIMResponse{IsError: true, Text: "缺少文档链接或标识 url 参数。"}
	}
	grant, err := ent.ResolveTaskGrant(ctx, connectorbroker.ResolveGrantRequest{
		OrganizationID: identity.DefaultOrganizationID, WorkspaceID: req.WorkspaceID, UserID: principal.SubjectID, Provider: req.Provider,
	})
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "尚未完成 " + req.Provider + " 个人文档授权，请前往「连接」页面授权后重试。"}
	}
	doc, err := ent.FetchTaskDocument(ctx, connectorbroker.FetchDocumentRequest{Grant: grant, URL: strings.TrimSpace(args.URL)})
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "读取 " + req.Provider + " 文档失败，请确认链接有效且拥有访问权限。"}
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "序列化文档失败。"}
	}
	return api.BuiltinIMResponse{OK: true, Text: string(encoded)}
}

func execBuiltinIMSendDM(ctx context.Context, ent enterpriseconnector.Service, _ identity.Principal, req api.BuiltinIMRequest) api.BuiltinIMResponse {
	var args struct {
		UserID string `json:"user_id"`
		Text   string `json:"text"`
	}
	if err := json.Unmarshal([]byte(req.Arguments), &args); err != nil || strings.TrimSpace(args.UserID) == "" || strings.TrimSpace(args.Text) == "" {
		return api.BuiltinIMResponse{IsError: true, Text: "缺少 user_id 或 text 参数。"}
	}
	cfg, err := ent.ResolveMessageChannel(ctx, identity.DefaultOrganizationID)
	if err != nil || !cfg.MessageEnabled || !strings.EqualFold(cfg.ID, req.Provider) {
		return api.BuiltinIMResponse{IsError: true, Text: "当前组织未启用 " + req.Provider + " 平台机器人消息通道。"}
	}
	if err = dispatchBuiltinIMDM(ctx, cfg, strings.TrimSpace(args.UserID), strings.TrimSpace(args.Text)); err != nil {
		return api.BuiltinIMResponse{IsError: true, Text: "发送 " + req.Provider + " 私聊消息失败。"}
	}
	return api.BuiltinIMResponse{OK: true, Text: "已发送私聊消息。"}
}

func dispatchBuiltinIMDM(ctx context.Context, cfg enterpriseconnector.MessageChannelConfig, userID, text string) error {
	switch cfg.ID {
	case "slack":
		return slackplugin.SendDirectTextByUserID(ctx, cfg.BotToken, userID, text)
	case "dingtalk":
		robotCode := cfg.RobotCode
		if strings.TrimSpace(robotCode) == "" {
			robotCode = cfg.AppID
		}
		return dingtalkplugin.SendDirectMarkdownByUserID(ctx, cfg.AppID, cfg.AppSecret, robotCode, userID, "通知", text)
	case "wecom":
		return wecomplugin.SendAppDirectMarkdownByUserID(ctx, cfg.ExternalTenantID, cfg.AppID, cfg.AppSecret, userID, text)
	default:
		return enterpriseconnector.ErrProviderUnavailable
	}
}

func findActiveEnterpriseConnection(ctx context.Context, ent enterpriseconnector.Service, principal identity.Principal, workspaceID, provider string) (enterpriseconnector.ContentConnection, bool) {
	conns, err := ent.ListConnections(ctx, toEnterprisePrincipal(principal), workspaceID)
	if err != nil {
		return enterpriseconnector.ContentConnection{}, false
	}
	for _, conn := range conns {
		if strings.EqualFold(conn.Provider, provider) && conn.Status == enterpriseconnector.ConnectionActive {
			return conn, true
		}
	}
	return enterpriseconnector.ContentConnection{}, false
}
