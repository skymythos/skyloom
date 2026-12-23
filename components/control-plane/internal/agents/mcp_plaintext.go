package agentsservice

import (
	"context"
	"log/slog"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

// EventMCPPlaintext 表示一个 Run 把带凭据的请求头发往 HTTP 地址。
const EventMCPPlaintext = "cowork.run.mcp_plaintext"

// recordPlaintextCredentials 在渲染出的 MCP 通过 HTTP 发送凭据请求头时记录一个 Run 事件，
// 让使用者知道凭据会以明文经过网络。事件只含请求头的名字，不含值。
// 同一 Run 里同一个 MCP 只有一个事件，恢复时重新渲染不会重复记录。
// 记录失败只写日志，不影响 Run。
func (s *Service) recordPlaintextCredentials(ctx context.Context, run automation.Run, endpoint automation.MCPEndpoint) {
	names := make([]string, 0, len(endpoint.Headers))
	for _, header := range endpoint.Headers {
		if mcpendpoint.IsCredentialHeader(header.Name) {
			names = append(names, header.Name)
		}
	}
	if s.Events == nil || !mcpendpoint.SendsCredentialsInPlaintext(endpoint.URL, names) {
		return
	}
	event := automation.Event{
		ID: runEventID(run, "mcp-plaintext:"+endpoint.Ref), WorkspaceID: run.WorkspaceID, Source: "cowork",
		Type: EventMCPPlaintext, Subject: run.DefinitionID, CorrelationID: run.CorrelationID, CausationID: run.EventID,
		Depth: run.EventDepth + 1,
		Data:  map[string]any{"runId": run.ID, "definitionId": run.DefinitionID, "ref": endpoint.Ref, "name": endpoint.Name, "headers": names},
	}
	if _, err := s.Events.Accept(ctx, event); err != nil {
		slog.Warn("record MCP plaintext credentials event failed", "runId", run.ID, "ref", endpoint.Ref)
	}
}
