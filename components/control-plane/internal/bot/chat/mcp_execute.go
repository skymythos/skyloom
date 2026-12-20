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
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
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
	if shared && w.config.SelectedMCP != nil && !selectionContainsArtifact(turn.MCPSelection, larkID) {
		servers = append(servers, w.autoChannelLarkServers(ctx, principal, turn, larkID)...)
	}
	return servers, nil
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

func (w *Worker) resolveEinoMCPTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	servers, err := w.effectiveTurnMCPServers(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	if len(servers) == 0 {
		return nil, "", nil
	}
	allTools, hasLark, err := w.collectRuntimeMCPTools(ctx, servers)
	if err != nil {
		return nil, "", err
	}
	var guidance string
	if hasLark {
		guidance = "Lark/Feishu MCP 已按需挂载。先用 lark_connections_list 查看可用连接，并用 lark_skill_read 读取对应流程 Skill。若提示缺少授权，请按以下指引协助用户完成授权：" + native.LarkCLIAuthorizationGuidance(turn.WorkspaceID)
	}
	return allTools, guidance, nil
}

func (w *Worker) collectRuntimeMCPTools(ctx context.Context, servers []native.MCPServer) ([]agentruntime.RuntimeTool, bool, error) {
	var allTools []agentruntime.RuntimeTool
	var hasLark bool
	seen := make(map[string]struct{})
	for _, srv := range servers {
		if srv.CapabilityID == builtinLarkMCPAssetID() || srv.CapabilityName == "lark" {
			hasLark = true
		}
		if srv.Type == "stdio" || strings.TrimSpace(srv.URL) == "" {
			continue
		}
		tools, err := w.discoverServerRuntimeTools(ctx, srv, seen)
		if err != nil {
			if errors.Is(err, agentruntime.ErrInvalidRuntimeTool) {
				return nil, false, err
			}
			continue
		}
		allTools = append(allTools, tools...)
	}
	return allTools, hasLark, nil
}

func (w *Worker) discoverServerRuntimeTools(ctx context.Context, srv native.MCPServer, seen map[string]struct{}) ([]agentruntime.RuntimeTool, error) {
	discCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	session, err := connectEinoMCPServer(discCtx, srv)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	res, err := session.ListTools(discCtx, &mcp.ListToolsParams{})
	if err != nil {
		return nil, err
	}
	defs := make([]agentruntime.RuntimeToolDefinition, 0, len(res.Tools))
	remoteNames := make(map[string]string, len(res.Tools))
	for _, t := range res.Tools {
		def, ok := buildEinoMCPToolDef(t, srv.ReadOnlyTools, seen)
		if !ok {
			continue
		}
		remoteNames[def.ProviderName()] = t.Name
		defs = append(defs, def)
	}
	if len(defs) == 0 {
		return nil, nil
	}
	return agentruntime.NewRuntimeTools(defs, einoMCPExecutor{server: srv, remoteNames: remoteNames})
}

func buildEinoMCPToolDef(t *mcp.Tool, readOnlyAllow []string, seen map[string]struct{}) (agentruntime.RuntimeToolDefinition, bool) {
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
	session, err := connectEinoMCPServer(callCtx, e.server)
	if err != nil {
		return nil, agentruntime.ErrRuntimeToolInvocation
	}
	defer func() { _ = session.Close() }()
	args := stripInjectedWorkspaceID(call.Arguments)
	res, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: remoteName, Arguments: json.RawMessage(args)})
	if err != nil {
		return nil, agentruntime.ErrRuntimeToolInvocation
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

func connectEinoMCPServer(ctx context.Context, srv native.MCPServer) (*mcp.ClientSession, error) {
	client := safehttp.NewDirect(60 * time.Second)
	client.Transport = einoHeaderTransport{base: client.Transport, headers: srv.Headers}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             srv.URL,
		HTTPClient:           client,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	return mcp.NewClient(&mcp.Implementation{Name: "fusion-eino-mcp", Version: "1"}, nil).Connect(ctx, transport, nil)
}

type einoHeaderTransport struct {
	base    http.RoundTripper
	headers []native.HTTPHeader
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
	return base.RoundTrip(cloned)
}
