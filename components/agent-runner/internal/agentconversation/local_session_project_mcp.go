package agentconversation

import (
	"context"
	"encoding/json"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const projectSessionServerName = "skymythos-project"

func (scope *localSessionTools) openProjectEndpoint(ctx context.Context, names []string) (native.MCPServer, func(), error) {
	server := mcp.NewServer(&mcp.Implementation{Name: projectSessionServerName, Version: "1"}, nil)
	readonly := []string{}
	for _, name := range names {
		definition, ok := sessiontools.ProjectTool(name)
		if !ok {
			return native.MCPServer{}, nil, ErrInvalid
		}
		if definition.ReadOnly {
			readonly = append(readonly, name)
		}
		if err := scope.addProjectTool(server, definition); err != nil {
			return native.MCPServer{}, nil, err
		}
	}
	return serveLocalSessionMCP(ctx, server, scope.request.TurnID, projectSessionServerName, readonly)
}

func (scope *localSessionTools) addProjectTool(server *mcp.Server, definition sessiontools.ProjectToolDefinition) error {
	var input jsonschema.Schema
	if json.Unmarshal([]byte(definition.InputSchema), &input) != nil {
		return ErrInvalid
	}
	validated, err := input.Resolve(nil)
	if err != nil {
		return err
	}
	no := false
	server.AddTool(&mcp.Tool{Name: definition.Name, Description: definition.Description, InputSchema: json.RawMessage(definition.InputSchema), OutputSchema: json.RawMessage(definition.OutputSchema), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: definition.ReadOnly, DestructiveHint: &no, OpenWorldHint: &no}}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return scope.handleProjectTool(ctx, request, definition, validated)
	})
	return nil
}

func (scope *localSessionTools) handleProjectTool(ctx context.Context, request *mcp.CallToolRequest, definition sessiontools.ProjectToolDefinition, validated *jsonschema.Resolved) (*mcp.CallToolResult, error) {
	if request == nil || request.Params == nil || request.Extra == nil {
		return nil, ErrInvalid
	}
	var args any
	if json.Unmarshal(request.Params.Arguments, &args) != nil || validated.Validate(args) != nil {
		return sessionToolError()
	}
	ctx, cancel := context.WithTimeout(ctx, definition.Timeout)
	defer cancel()
	out, recoverable, err := scope.executeProjectTool(ctx, definition.Name, request.Params.Arguments, request.Extra.Header.Get("X-Fusion-MCP-Request-ID"))
	if err != nil {
		return projectSessionToolError(err, recoverable)
	}
	if len(out) > definition.MaxOutputBytes {
		return sessionToolError()
	}
	var value any
	if json.Unmarshal(out, &value) != nil {
		return sessionToolError()
	}
	return &mcp.CallToolResult{StructuredContent: value, Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil
}

func projectSessionToolError(err error, recoverable bool) (*mcp.CallToolResult, error) {
	if !recoverable {
		return sessionToolError()
	}
	var code, action string
	switch {
	case errors.Is(err, ErrConflict):
		code = "tool_state_changed"
		action = "当前工作状态或版本已变化。先只读查询最新派发与 Thread 状态，再决定合法的下一步；不要按旧版本重复写入，也不要认定先前操作未执行。"
	case errors.Is(err, ErrNotFound):
		code = "tool_resource_not_found"
		action = "当前授权范围中未找到该记录。先召回工作并定位有效身份；记录不存在不证明先前副作用未发生，结果未知时先对账，不自动重试写操作。"
	case errors.Is(err, ErrInvalid):
		code = "tool_invalid_arguments"
		action = "工具参数不符合当前契约。先按工具输入 Schema 修正缺失项、类型或取值范围后重试；不要用相同参数重复调用。"
	default:
		return sessionToolError()
	}
	return projectSessionRecovery(code, action), nil
}

func projectSessionRecovery(code, action string) *mcp.CallToolResult {
	raw, _ := json.Marshal(map[string]string{"code": code, "nextAction": action})
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
}
