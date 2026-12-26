package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const einoMCPMaxOutput = 1 << 20

func builtinLarkMCPAssetID() string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("fusion://builtin-mcp/lark")).String()
}

func (w *Worker) effectiveTurnMCPServers(ctx context.Context, principal iam.Principal, turn Turn) ([]native.MCPServer, error) {
	groupID, providerID, tenantID, shared, audienceOK := TrustedLarkAudience(ctx, principal, turn)
	larkID := builtinLarkMCPAssetID()
	if shared && !audienceOK {
		turn.MCPSelection = stripSelectionArtifact(turn.MCPSelection, larkID)
		return w.selectedMCPServers(ctx, principal, turn)
	}
	if shared {
		ctx = mcpgateway.WithBindingPurpose(ctx, mcpgatewayv1.FormatLarkSharedGroupPurpose(providerID, tenantID, groupID))
	}
	servers, err := w.selectedMCPServers(ctx, principal, turn)
	if err != nil {
		return nil, err
	}
	imDirect := !shared && audienceOK && (IsIMChannelTurn(ctx) || hasIMOriginInstruction(turn.Instructions))
	if (shared || imDirect) && w.config.SelectedMCP != nil && !selectionContainsArtifact(turn.MCPSelection, larkID) {
		servers = append(servers, w.autoChannelLarkServers(ctx, principal, turn, larkID)...)
	}
	return servers, nil
}

func ResolveDirectLarkRuntimeTools(ctx context.Context, resolver SelectedMCPResolver, policy mcpendpoint.Policy, consoleBase func(context.Context) (string, error), principal iam.Principal, workspaceID, turnID string) ([]agentruntime.RuntimeTool, string, error) {
	if resolver == nil || principal.SubjectID == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(turnID) == "" {
		return nil, "", nil
	}
	helper := &Worker{config: WorkerConfig{SelectedMCP: resolver, MCPPolicy: policy, ConsolePublicBaseURL: consoleBase}}
	turn := Turn{
		ID: turnID, UserID: principal.SubjectID, WorkspaceID: workspaceID,
		MCPSelection: &artifactruntime.Selection{
			EnvironmentID: "default",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: builtinLarkMCPAssetID(), Version: "1.0.0", TemplateVersion: "1.0.0"}},
		},
	}
	servers, err := helper.selectedMCPServers(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	if len(servers) == 0 {
		return nil, "", nil
	}
	authGuidance := native.LarkAuthorizationGuidanceWithBaseURL(helper.consolePublicBaseURL(ctx), workspaceID)
	tools, hasLark, diagnostics, err := helper.collectRuntimeMCPTools(ctx, servers, authGuidance, agentruntime.RuntimeToolScopeIdentity)
	if err != nil {
		return nil, "", err
	}
	return tools, formatLarkMCPPrompt(hasLark, diagnostics, authGuidance), nil
}

func formatLarkMCPPrompt(hasLark bool, diagnostics []string, authGuidance string) string {
	var parts []string
	if hasLark {
		parts = append(parts, "Lark/Feishu MCP 已按需挂载。先用 lark_connections_list 查看可用连接，并用 lark_skill_read 读取对应流程 Skill。若提示缺少授权，请按以下指引协助用户完成授权："+authGuidance)
	}
	if len(diagnostics) > 0 {
		parts = append(parts, "以下 MCP 本轮未成功挂载，请勿假定其工具可用，并如实向用户说明原因："+strings.Join(diagnostics, "；"))
	}
	return strings.Join(parts, "\n")
}

func (w *Worker) autoChannelLarkServers(ctx context.Context, principal iam.Principal, turn Turn, larkID string) []native.MCPServer {
	autoTurn := turn
	autoTurn.MCPSelection = &artifactruntime.Selection{
		EnvironmentID: defaultEnvID(turn.MCPSelection),
		Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: larkID, Version: "1.0.0", TemplateVersion: "1.0.0"}},
	}
	autoServers, autoErr := w.selectedMCPServers(ctx, principal, autoTurn)
	if autoErr != nil {
		return nil
	}
	return autoServers
}

func defaultEnvID(sel *artifactruntime.Selection) string {
	if sel != nil && strings.TrimSpace(sel.EnvironmentID) != "" {
		return strings.TrimSpace(sel.EnvironmentID)
	}
	return "default"
}

func selectionContainsArtifact(sel *artifactruntime.Selection, assetID string) bool {
	if sel == nil {
		return false
	}
	for _, b := range sel.Artifacts {
		if b.ID == assetID {
			return true
		}
	}
	return false
}

func stripSelectionArtifact(sel *artifactruntime.Selection, assetID string) *artifactruntime.Selection {
	if sel == nil {
		return nil
	}
	filtered := make([]artifactruntime.Binding, 0, len(sel.Artifacts))
	for _, b := range sel.Artifacts {
		if b.ID != assetID {
			filtered = append(filtered, b)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return &artifactruntime.Selection{EnvironmentID: sel.EnvironmentID, Artifacts: filtered}
}

func (w *Worker) consolePublicBaseURL(ctx context.Context) string {
	if w == nil || w.config.ConsolePublicBaseURL == nil {
		return ""
	}
	u, err := w.config.ConsolePublicBaseURL(ctx)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u)
}

func isLarkMCPServer(srv native.MCPServer) bool {
	return srv.CapabilityID == builtinLarkMCPAssetID() || srv.CapabilityName == "lark"
}

func mcpServerDisplayName(srv native.MCPServer) string {
	if name := strings.TrimSpace(srv.CapabilityName); name != "" {
		return name
	}
	if name := strings.TrimSpace(srv.Name); name != "" {
		return name
	}
	return "MCP"
}

type mcpErrorRule struct {
	statusMin, statusMax int64
	tokens               []string
	category             string
	isAuth               bool
}

var mcpErrorRules = []mcpErrorRule{
	{statusMin: http.StatusUnauthorized, statusMax: http.StatusUnauthorized, tokens: []string{"401", "unauthorized"}, category: "鉴权未通过或未授权", isAuth: true},
	{statusMin: http.StatusForbidden, statusMax: http.StatusForbidden, tokens: []string{"403", "forbidden"}, category: "鉴权未通过或未授权", isAuth: true},
	{statusMin: http.StatusNotFound, statusMax: http.StatusMethodNotAllowed, tokens: []string{"404", "405", "not found", "method not allowed"}, category: "远端协议路径不匹配"},
	{statusMin: 500, statusMax: 599, tokens: []string{"500", "502", "503", "504", "bad gateway", "service unavailable", "internal server error"}, category: "远端服务异常"},
	{tokens: []string{"timeout", "deadline exceeded"}, category: "连接超时"},
}

func containsAnyToken(lower string, tokens []string) bool {
	for _, token := range tokens {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func classifyMCPErrorCategory(err error, statusCode int64) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接超时", false
	}
	for _, rule := range mcpErrorRules {
		if rule.statusMin > 0 && statusCode >= rule.statusMin && statusCode <= rule.statusMax {
			return rule.category, rule.isAuth
		}
	}
	lower := strings.ToLower(err.Error())
	for _, rule := range mcpErrorRules {
		if containsAnyToken(lower, rule.tokens) {
			return rule.category, rule.isAuth
		}
	}
	return "网络或握手失败", false
}

func encodeMCPErrorPayload(message string) (json.RawMessage, error) {
	return json.Marshal(struct {
		Content string `json:"content"`
		IsError bool   `json:"isError"`
	}{
		Content: message,
		IsError: true,
	})
}

func (w *Worker) resolveEinoMCPTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	servers, err := w.effectiveTurnMCPServers(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	if len(servers) == 0 {
		return nil, "", nil
	}
	authGuidance := native.LarkAuthorizationGuidanceWithBaseURL(w.consolePublicBaseURL(ctx), turn.WorkspaceID)
	allTools, hasLark, diagnostics, err := w.collectRuntimeMCPTools(ctx, servers, authGuidance, "")
	if err != nil {
		return nil, "", err
	}
	return allTools, formatLarkMCPPrompt(hasLark, diagnostics, authGuidance), nil
}

func (w *Worker) collectRuntimeMCPTools(ctx context.Context, servers []native.MCPServer, larkAuthGuidance string, scope agentruntime.RuntimeToolScope) ([]agentruntime.RuntimeTool, bool, []string, error) {
	var allTools []agentruntime.RuntimeTool
	var diagnostics []string
	var hasLark bool
	seen := make(map[string]struct{})
	for _, srv := range servers {
		tools, larkOK, diag, err := w.collectSingleServerMCPTools(ctx, srv, seen, larkAuthGuidance, scope)
		if err != nil {
			return nil, false, nil, err
		}
		if diag != "" {
			diagnostics = append(diagnostics, diag)
		}
		hasLark = hasLark || larkOK
		allTools = append(allTools, tools...)
	}
	return allTools, hasLark, diagnostics, nil
}

func (w *Worker) collectSingleServerMCPTools(ctx context.Context, srv native.MCPServer, seen map[string]struct{}, larkAuthGuidance string, scope agentruntime.RuntimeToolScope) ([]agentruntime.RuntimeTool, bool, string, error) {
	display := mcpServerDisplayName(srv)
	if srv.Type == "stdio" || strings.TrimSpace(srv.URL) == "" {
		return nil, false, display + "（当前运行环境不支持 stdio 或未配置远端地址）", nil
	}
	tools, statusCode, err := w.discoverServerRuntimeTools(ctx, srv, seen, scope)
	if err != nil {
		if errors.Is(err, agentruntime.ErrInvalidRuntimeTool) {
			return nil, false, "", err
		}
		category, isAuth := classifyMCPErrorCategory(err, statusCode)
		msg := display + "（" + category + "）"
		if isLarkMCPServer(srv) && isAuth {
			msg += "，请引导用户完成授权：" + larkAuthGuidance
		}
		return nil, false, msg, nil
	}
	if len(tools) == 0 {
		return nil, false, display + "（未暴露可用工具）", nil
	}
	return tools, isLarkMCPServer(srv), "", nil
}

func (w *Worker) discoverServerRuntimeTools(ctx context.Context, srv native.MCPServer, seen map[string]struct{}, scope agentruntime.RuntimeToolScope) ([]agentruntime.RuntimeTool, int64, error) {
	discCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var lastStatus atomic.Int64
	session, err := connectEinoMCPServer(discCtx, srv, &lastStatus)
	if err != nil {
		return nil, lastStatus.Load(), err
	}
	defer func() { _ = session.Close() }()
	res, err := session.ListTools(discCtx, &mcp.ListToolsParams{})
	if err != nil {
		return nil, lastStatus.Load(), err
	}
	defs := make([]agentruntime.RuntimeToolDefinition, 0, len(res.Tools))
	remoteNames := make(map[string]string, len(res.Tools))
	for _, t := range res.Tools {
		def, ok := buildEinoMCPToolDef(t, srv.ReadOnlyTools, seen, scope)
		if !ok {
			continue
		}
		remoteNames[def.ProviderName()] = t.Name
		defs = append(defs, def)
	}
	if len(defs) == 0 {
		return nil, 0, nil
	}
	tools, err := agentruntime.NewRuntimeTools(defs, einoMCPExecutor{server: srv, remoteNames: remoteNames})
	return tools, lastStatus.Load(), err
}

func buildEinoMCPToolDef(t *mcp.Tool, readOnlyAllow []string, seen map[string]struct{}, scope agentruntime.RuntimeToolScope) (agentruntime.RuntimeToolDefinition, bool) {
	if t == nil || t.Name == "" {
		return agentruntime.RuntimeToolDefinition{}, false
	}
	if len(readOnlyAllow) > 0 && !slices.Contains(readOnlyAllow, t.Name) {
		return agentruntime.RuntimeToolDefinition{}, false
	}
	localName := normalizeRuntimeToolName(t.Name)
	if _, dup := seen[localName]; dup {
		return agentruntime.RuntimeToolDefinition{}, false
	}
	seen[localName] = struct{}{}
	desc := strings.TrimSpace(t.Description)
	if desc == "" {
		desc = t.Name
	}
	if len(desc) > 2048 {
		desc = desc[:2048]
	}
	inSchema := sanitizeRuntimeInputSchema(t.InputSchema)
	outSchema := json.RawMessage(`{"type":"object"}`)
	return agentruntime.RuntimeToolDefinition{
		Kind:           agentruntime.RuntimeToolCommand,
		Scope:          scope,
		Name:           localName,
		Version:        "v1",
		Description:    desc,
		InputSchema:    inSchema,
		OutputSchema:   outSchema,
		Timeout:        65 * time.Second,
		MaxOutputBytes: einoMCPMaxOutput,
	}, true
}

func isToolNameRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
}

func normalizeRuntimeToolName(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		if isToolNameRune(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	name := b.String()
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "mcp_" + name
	}
	if len(name) <= 48 {
		return name
	}
	sum := sha256.Sum256([]byte(raw))
	suffix := "_" + hex.EncodeToString(sum[:4])
	return name[:48-len(suffix)] + suffix
}

func sanitizeRuntimeInputSchema(schema any) json.RawMessage {
	raw, err := json.Marshal(schema)
	if err != nil || !agentruntime.ValidToolSchema(raw) || agentruntime.DeclaresPlatformBoundInput(raw) {
		return json.RawMessage(`{"type":"object"}`)
	}
	if _, err := agentruntime.CompileToolSchema(raw, "mcp-check.schema.json"); err != nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	return raw
}

type einoMCPExecutor struct {
	server      native.MCPServer
	remoteNames map[string]string
}

func (e einoMCPExecutor) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	remoteName := e.remoteNames[call.Name]
	if remoteName == "" {
		return nil, agentruntime.ErrRuntimeToolInvocation
	}
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var lastStatus atomic.Int64
	session, err := connectEinoMCPServer(callCtx, e.server, &lastStatus)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		category, _ := classifyMCPErrorCategory(err, lastStatus.Load())
		return encodeMCPErrorPayload(mcpServerDisplayName(e.server) + " 调用失败：" + category)
	}
	defer func() { _ = session.Close() }()
	args := stripInjectedWorkspaceID(call.Arguments)
	res, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: remoteName, Arguments: json.RawMessage(args)})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		category, _ := classifyMCPErrorCategory(err, lastStatus.Load())
		return encodeMCPErrorPayload(mcpServerDisplayName(e.server) + " 调用失败：" + category)
	}
	return encodeMCPCallResult(res)
}

func stripInjectedWorkspaceID(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	delete(obj, "workspaceId")
	encoded, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return encoded
}

func encodeMCPCallResult(res *mcp.CallToolResult) (json.RawMessage, error) {
	if res == nil {
		return json.RawMessage(`{"content":""}`), nil
	}
	var texts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, tc.Text)
		}
	}
	payload, err := json.Marshal(struct {
		Content string `json:"content"`
		IsError bool   `json:"isError,omitempty"`
	}{
		Content: strings.Join(texts, "\n"),
		IsError: res.IsError,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

func connectEinoMCPServer(ctx context.Context, srv native.MCPServer, lastStatus *atomic.Int64) (*mcp.ClientSession, error) {
	client := safehttp.NewDirect(60 * time.Second)
	client.Transport = einoHeaderTransport{base: client.Transport, headers: srv.Headers, lastStatus: lastStatus}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             srv.URL,
		HTTPClient:           client,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	return mcp.NewClient(&mcp.Implementation{Name: "fusion-eino-mcp", Version: "1"}, nil).Connect(ctx, transport, nil)
}

type einoHeaderTransport struct {
	base       http.RoundTripper
	headers    []native.HTTPHeader
	lastStatus *atomic.Int64
}

func (t einoHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	for _, h := range t.headers {
		if h.Name != "" && h.Value != "" {
			cloned.Header.Set(h.Name, h.Value)
		}
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(cloned)
	if resp != nil && t.lastStatus != nil && resp.StatusCode >= 400 {
		t.lastStatus.Store(int64(resp.StatusCode))
	}
	return resp, err
}
