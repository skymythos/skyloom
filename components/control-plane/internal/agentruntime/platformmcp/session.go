// Package platformmcp adapts one authorized Agent Bot Turn's platform
// capabilities to the official Model Context Protocol. The MCP server is
// intentionally turn-local: it receives no database, Kubernetes, credential,
// or OpenAPI handle, only already-authorized RuntimeTool projections.
package platformmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	ErrInvalidSession     = errors.New("platform MCP session is invalid")
	ErrToolCall           = errors.New("platform MCP tool call failed")
	ErrToolTimeout        = fmt.Errorf("%w: timeout", ErrToolCall)
	ErrToolOutputTooLarge = fmt.Errorf("%w: output too large", ErrToolCall)
	ErrToolOutputInvalid  = fmt.Errorf("%w: invalid output", ErrToolCall)
)

const (
	sourceCallIDMetaKey        = "fusion.io/sourceCallId"
	maxSourceCallIDBytes       = 512
	toolErrorCall              = "tool_invocation_failed"
	toolErrorTimeout           = "tool_timeout"
	toolErrorOutputTooLarge    = "tool_output_too_large"
	toolErrorOutputInvalid     = "invalid_tool_output"
	toolErrorOperationRejected = "platform_operation_rejected"
)

type Session struct {
	client *mcp.ClientSession
	server *mcp.ServerSession
}

func NewSession(ctx context.Context, turnID, workspaceID string, tools []agentruntime.RuntimeTool) (*Session, error) {
	server, err := NewServer(turnID, workspaceID, tools)
	if err != nil {
		return nil, err
	}

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		return nil, ErrInvalidSession
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fusion-agent-bot", Version: "v1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		_ = serverSession.Close()
		return nil, ErrInvalidSession
	}
	return &Session{client: clientSession, server: serverSession}, nil
}

// NewServer creates the Control Plane-owned MCP server for one authorized
// Turn. The returned server contains only frozen RuntimeTool projections.
func NewServer(turnID, workspaceID string, tools []agentruntime.RuntimeTool) (*mcp.Server, error) {
	turnID, workspaceID = strings.TrimSpace(turnID), strings.TrimSpace(workspaceID)
	if turnID == "" || len(tools) == 0 {
		return nil, ErrInvalidSession
	}
	if workspaceID == "" {
		for _, tool := range tools {
			if tool.Definition().Scope != agentruntime.RuntimeToolScopeIdentity {
				return nil, ErrInvalidSession
			}
		}
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "skymythos-platform", Version: "v1"}, nil)
	for _, runtimeTool := range tools {
		tool := runtimeTool
		definition := tool.Definition()
		readOnly := definition.Kind == agentruntime.RuntimeToolQuery
		destructive := false
		server.AddTool(&mcp.Tool{
			Meta: interactionMetadata(definition),
			Name: definition.ProviderName(), Description: definition.Description,
			InputSchema: definition.InputSchema, OutputSchema: definition.OutputSchema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &destructive, OpenWorldHint: &destructive},
		}, func(callContext context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if request == nil || request.Params == nil {
				return nil, ErrToolCall
			}
			callContext, cancel := context.WithTimeout(callContext, definition.Timeout)
			defer cancel()
			sourceCallID, _ := request.Params.Meta[sourceCallIDMetaKey].(string)
			if len(sourceCallID) > maxSourceCallIDBytes {
				sourceCallID = ""
			}
			if sourceCallID == "" && request.Extra != nil {
				sourceCallID = request.Extra.Header.Get("X-Fusion-MCP-Request-ID")
			}
			output, err := tool.Execute(callContext, agentruntime.RuntimeToolCall{TurnID: turnID, WorkspaceID: workspaceID, Name: definition.ProviderName(), Arguments: request.Params.Arguments, SourceCallID: sourceCallID})
			if callContext.Err() != nil {
				return toolErrorResult(toolErrorTimeout), nil
			}
			if err != nil {
				return runtimeToolErrorResult(err), nil
			}
			if len(output) > definition.MaxOutputBytes {
				return toolErrorResult(toolErrorOutputTooLarge), nil
			}
			var structured any
			if json.Unmarshal(output, &structured) != nil || !tool.ValidateOutput(structured) {
				return toolErrorResult(toolErrorOutputInvalid), nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(output)}}, StructuredContent: structured}, nil
		})
	}
	return server, nil
}

func interactionMetadata(definition agentruntime.RuntimeToolDefinition) mcp.Meta {
	switch definition.Interaction {
	case agentruntime.RuntimeInteractionUserQuestion, agentruntime.RuntimeInteractionDurableJob:
		return mcp.Meta{"fusion.io/interaction": map[string]any{"kind": string(definition.Interaction), "waitPolicy": "bounded", "timeoutSeconds": int(definition.Timeout / time.Second)}}
	default:
		return nil
	}
}

func (session *Session) CallTool(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	return session.CallToolWithSourceID(ctx, name, arguments, "")
}

// CallToolWithSourceID carries the provider call ID independently of model arguments.
func (session *Session) CallToolWithSourceID(ctx context.Context, name string, arguments json.RawMessage, sourceCallID string) (json.RawMessage, error) {
	if session == nil || session.client == nil {
		return nil, ErrToolCall
	}
	params, err := CallToolParamsWithSourceID(name, arguments, sourceCallID)
	if err != nil {
		return nil, err
	}
	result, err := session.client.CallTool(ctx, params)
	if err != nil || result == nil {
		return nil, ErrToolCall
	}
	if result.IsError {
		return nil, classifiedToolError(result)
	}
	if result.StructuredContent == nil {
		return nil, ErrToolCall
	}
	output, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return nil, ErrToolCall
	}
	return output, nil
}

// CallToolParamsWithSourceID attaches the trusted provider call ID to MCP metadata.
func CallToolParamsWithSourceID(name string, arguments json.RawMessage, sourceCallID string) (*mcp.CallToolParams, error) {
	if len(sourceCallID) > maxSourceCallIDBytes || strings.TrimSpace(name) == "" || !json.Valid(arguments) {
		return nil, ErrToolCall
	}
	var input map[string]any
	if json.Unmarshal(arguments, &input) != nil || input == nil {
		return nil, ErrToolCall
	}
	params := &mcp.CallToolParams{Name: name, Arguments: input}
	if sourceCallID != "" {
		params.Meta = mcp.Meta{sourceCallIDMetaKey: sourceCallID}
	}
	return params, nil
}

func toolErrorResult(code string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}}}
}

func classifiedToolError(result *mcp.CallToolResult) error {
	if result != nil && len(result.Content) == 1 {
		if content, ok := result.Content[0].(*mcp.TextContent); ok {
			switch content.Text {
			case toolErrorTimeout:
				return ErrToolTimeout
			case toolErrorOutputTooLarge:
				return ErrToolOutputTooLarge
			case toolErrorOutputInvalid:
				return ErrToolOutputInvalid
			case toolErrorOperationRejected:
				return agentruntime.ErrPlatformOperationRejected
			}
			return classifiedRecoveryToolError(content.Text)
		}
	}
	return ErrToolCall
}

func (session *Session) Close() error {
	if session == nil {
		return nil
	}
	var clientErr, serverErr error
	if session.client != nil {
		clientErr = session.client.Close()
	}
	if session.server != nil {
		serverErr = session.server.Close()
	}
	return errors.Join(clientErr, serverErr)
}
