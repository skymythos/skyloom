package managed

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	acp "github.com/coder/acp-go-sdk"
)

type acpRPCMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Params json.RawMessage `json:"params"`
}

type acpOutputBuffer struct {
	buf              strings.Builder
	sawToolSinceText bool
}

func (b *acpOutputBuffer) MarkToolBoundary() {
	if b.buf.Len() > 0 {
		b.sawToolSinceText = true
	}
}

func (b *acpOutputBuffer) WriteChunk(text string) {
	if text == "" {
		return
	}
	if b.sawToolSinceText && b.buf.Len() > 0 {
		cur := b.buf.String()
		switch {
		case strings.HasSuffix(cur, "\n\n") || strings.HasPrefix(text, "\n\n"):
		case strings.HasSuffix(cur, "\n") && strings.HasPrefix(text, "\n"):
		case strings.HasSuffix(cur, "\n") || strings.HasPrefix(text, "\n"):
			b.buf.WriteByte('\n')
		default:
			b.buf.WriteString("\n\n")
		}
		b.sawToolSinceText = false
	}
	b.buf.WriteString(text)
}

func (b *acpOutputBuffer) WriteRaw(text string) {
	b.buf.WriteString(text)
}

func (b *acpOutputBuffer) String() string {
	return b.buf.String()
}

func appendACPText(output *acpOutputBuffer, raw json.RawMessage, sessionID string) {
	var event acp.SessionNotification
	if sessionID == "" || json.Unmarshal(raw, &event) != nil || string(event.SessionId) != sessionID {
		return
	}
	if event.Update.ToolCall != nil || event.Update.ToolCallUpdate != nil {
		output.MarkToolBoundary()
	}
	if chunk := event.Update.AgentMessageChunk; chunk != nil && chunk.Content.Text != nil {
		output.WriteChunk(chunk.Content.Text.Text)
	}
}

func (stage acpDriveStage) method() string {
	switch stage {
	case acpStageAwaitInit:
		return "initialize"
	case acpStageAwaitLoad:
		return "session/load"
	case acpStageAwaitSession:
		return "session/new"
	default:
		return "session/prompt"
	}
}

func (stage acpDriveStage) requestID() int {
	switch stage {
	case acpStageAwaitInit:
		return acpInitRequestID
	case acpStageAwaitLoad:
		return acpSessionLoadRequestID
	case acpStageAwaitSession:
		return acpSessionNewRequestID
	default:
		return acpPromptRequestID
	}
}

func acpPromptOutcome(raw json.RawMessage) error {
	var response acp.PromptResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return fmt.Errorf("decode ACP session/prompt result: %w", err)
	}
	if response.StopReason != acp.StopReasonEndTurn {
		return fmt.Errorf("ACP turn stopped with reason %q", response.StopReason)
	}
	if err := acpSessionFailureError(response.Meta); err != nil {
		return err
	}
	return nil
}

func managedACPInitialize() acp.InitializeRequest {
	return acp.InitializeRequest{
		ProtocolVersion: 1,
		ClientCapabilities: acp.ClientCapabilities{Meta: map[string]any{
			"jetbrains": map[string]any{"air": map[string]any{"version": 1, "capabilities": []string{"sessionFailure"}}},
		}},
	}
}

func acpSessionFailureError(meta map[string]any) error {
	jetBrains, _ := meta["jetbrains"].(map[string]any)
	air, _ := jetBrains["air"].(map[string]any)
	failure, _ := air["sessionFailure"].(map[string]any)
	if len(failure) == 0 {
		return nil
	}
	phase := strings.ToLower(strings.TrimSpace(stringField(failure, "phase")))
	if phase == "cleared" || phase == "resolved" {
		return nil
	}
	detail := firstNonEmpty(stringField(failure, "safeMessage"), stringField(failure, "title"))
	if phase != "active" && detail == "" && stringField(failure, "severity") == "" && stringField(failure, "category") == "" {
		return nil
	}
	if detail == "" {
		return fmt.Errorf("ACP reported active session failure")
	}
	return fmt.Errorf("ACP reported active session failure: %s", detail)
}

func stringField(fields map[string]any, key string) string {
	val, _ := fields[key].(string)
	return strings.TrimSpace(val)
}

// autoApproveACPPermission selects allow_once (falling back to allow_always) for
// unattended managed DAG nodes so ACP permission prompts do not stall runs.
func autoApproveACPPermission(raw json.RawMessage) acp.RequestPermissionResponse {
	return selectACPPermissionOption(raw, acp.PermissionOptionKindAllowOnce, acp.PermissionOptionKindAllowAlways)
}

func rejectACPPermission(raw json.RawMessage) acp.RequestPermissionResponse {
	return selectACPPermissionOption(raw, acp.PermissionOptionKindRejectOnce, acp.PermissionOptionKindRejectAlways)
}

func selectACPPermissionOption(raw json.RawMessage, preferred ...acp.PermissionOptionKind) acp.RequestPermissionResponse {
	var req acp.RequestPermissionRequest
	if json.Unmarshal(raw, &req) != nil {
		return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}
	}
	for _, want := range preferred {
		for _, opt := range req.Options {
			if opt.Kind == want {
				return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(opt.OptionId)}
			}
		}
	}
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}
}

func handleACPPermissionRequest(conn io.Writer, opts RemoteACPOptions, rpc acpRPCMsg, res NodeResult, stage acpDriveStage) (NodeResult, acpDriveStage, error) {
	if !opts.Node.ToolPolicies.HasNonAllowRules() {
		return res, stage, sendACPPermissionReply(conn, rpc.ID, autoApproveACPPermission(rpc.Params))
	}
	serverName, toolName, argsJSON := extractACPPermissionTarget(rpc.Params)
	switch opts.Node.ToolPolicies.EvaluateServer(serverName, toolName) {
	case ToolPolicyDeny:
		return res, stage, sendACPPermissionReply(conn, rpc.ID, rejectACPPermission(rpc.Params))
	case ToolPolicyAsk:
		serverName, valid := resolveApprovalServer(opts.Node, serverName, toolName)
		if !valid {
			return res, stage, sendACPPermissionReply(conn, rpc.ID, rejectACPPermission(rpc.Params))
		}
		return requestToolApproval(conn, opts, rpc, res, stage, serverName, toolName, argsJSON)
	default:
		return res, stage, sendACPPermissionReply(conn, rpc.ID, autoApproveACPPermission(rpc.Params))
	}
}

func resolveApprovalServer(node NodeSpec, server, tool string) (string, bool) {
	if server != "" && node.Materialize != nil {
		return server, slices.ContainsFunc(node.Materialize.MCPServers, func(s MCPServerSpec) bool { return s.Name == server })
	}
	if server == "" && len(node.ToolPolicies.Servers) != 0 {
		name := uniqueApprovalServer(node, tool)
		return name, name != ""
	}
	return server, true
}

func uniqueApprovalServer(node NodeSpec, tool string) string {
	if node.Materialize == nil {
		return ""
	}
	var name string
	for _, server := range node.Materialize.MCPServers {
		if server.Name == "fusion-managed" && tool != "fusion_create_task" && tool != "fusion_get_task" {
			continue
		}
		if node.ToolPolicies.EvaluateServer(server.Name, tool) != ToolPolicyAsk {
			continue
		}
		if name != "" {
			return ""
		}
		name = server.Name
	}
	return name
}

func requestToolApproval(conn io.Writer, opts RemoteACPOptions, rpc acpRPCMsg, res NodeResult, stage acpDriveStage, server, tool, args string) (NodeResult, acpDriveStage, error) {
	once := selectACPPermissionOption(rpc.Params, acp.PermissionOptionKindAllowOnce)
	digest, err := api.ToolArgumentsHash(json.RawMessage(args))
	if err != nil || once.Outcome.Selected == nil {
		return res, stage, sendACPPermissionReply(conn, rpc.ID, rejectACPPermission(rpc.Params))
	}
	grant := opts.approvalGrant
	if opts.confirmApproval != nil && !grant.Confirmed && grant.matches(server, tool, digest) {
		ok, err := opts.confirmApproval()
		if err != nil {
			return res, acpStageDone, err
		}
		if ok {
			return res, stage, sendACPPermissionReply(conn, rpc.ID, once)
		}
	}
	if err := sendACPPermissionReply(conn, rpc.ID, rejectACPPermission(rpc.Params)); err != nil {
		return res, acpStageDone, err
	}
	res.State = string(StateWaiting)
	res.PendingApproval = &ToolApprovalRequest{
		ApprovalID:    newApprovalID(),
		ToolName:      qualifiedToolName(server, tool),
		ArgumentsJSON: args,
		NodeID:        opts.Node.ID,
		Attempt:       opts.Attempt,
		RequestedAt:   time.Now().UTC(),
	}
	return res, acpStageDone, nil
}

func sendACPPermissionReply(conn io.Writer, id json.RawMessage, result acp.RequestPermissionResponse) error {
	if conn == nil {
		return io.ErrClosedPipe
	}
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return sendJSONLine(conn, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func extractACPPermissionTarget(raw json.RawMessage) (serverName, toolName, argsJSON string) {
	type toolInfo struct {
		MCPServer string `json:"mcpServer"`
		ToolName  string `json:"toolName"`
		Name      string `json:"name"`
	}
	var req struct {
		ToolCall struct {
			Title *string `json:"title"`
			Meta  struct {
				MCPServer  string   `json:"mcpServer"`
				ToolName   string   `json:"toolName"`
				ClaudeCode toolInfo `json:"claudeCode"`
				DSHTool    toolInfo `json:"fusion/dsh-tool"`
			} `json:"_meta"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return "", "", ""
	}
	argsJSON = string(req.ToolCall.RawInput)
	meta := req.ToolCall.Meta
	serverName = firstNonEmpty(meta.MCPServer, meta.ClaudeCode.MCPServer, meta.DSHTool.MCPServer)
	candidate := firstNonEmpty(meta.ToolName, meta.ClaudeCode.ToolName, meta.ClaudeCode.Name, meta.DSHTool.ToolName, meta.DSHTool.Name)
	if candidate == "" && req.ToolCall.Title != nil {
		candidate = strings.TrimSpace(*req.ToolCall.Title)
	}
	if srv, tool, ok := splitACPQualifiedMCPTool(candidate); ok {
		if serverName != "" && serverName != srv {
			return "", "", argsJSON
		}
		serverName = srv
		toolName = tool
	} else {
		toolName = candidate
	}
	return strings.TrimSpace(serverName), strings.TrimSpace(toolName), argsJSON
}

func splitACPQualifiedMCPTool(raw string) (string, string, bool) {
	if rest, ok := strings.CutPrefix(strings.TrimSpace(raw), "mcp__"); ok {
		if srv, tool, hasSep := strings.Cut(rest, "__"); hasSep && srv != "" && tool != "" {
			return srv, tool, true
		}
	}
	return "", "", false
}

func qualifiedToolName(serverName, toolName string) string {
	srv := strings.TrimSpace(serverName)
	tool := strings.TrimSpace(toolName)
	if srv != "" && tool != "" {
		return srv + ":" + tool
	}
	return tool
}
