package agentconversation

import (
	"context"
	"encoding/json"
	"sync"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (scope *localSessionTools) openEndpoints(ctx context.Context, names []string) ([]native.MCPServer, func(), error) {
	pure, project, question, browser := splitLocalToolNames(names)
	endpoints := []native.MCPServer{}
	closes := []func(){}
	cleanup := func() {
		for _, closeEndpoint := range closes {
			closeEndpoint()
		}
	}
	if len(pure) > 0 {
		endpoint, closeEndpoint, err := scope.openPureEndpoint(ctx, pure)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		endpoints = append(endpoints, endpoint)
		closes = append(closes, closeEndpoint)
	}
	if question {
		endpoint, closeEndpoint, err := scope.openQuestionEndpoint(ctx)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		endpoints = append(endpoints, endpoint)
		closes = append(closes, closeEndpoint)
	}
	if browser {
		endpoint, closeEndpoint, err := scope.openBrowserEndpoint(ctx)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		endpoints = append(endpoints, endpoint)
		closes = append(closes, closeEndpoint)
	}
	if len(project) > 0 {
		endpoint, closeEndpoint, err := scope.openProjectEndpoint(ctx, project)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		endpoints = append(endpoints, endpoint)
		closes = append(closes, closeEndpoint)
	}
	var once sync.Once
	return endpoints, func() { once.Do(cleanup) }, nil
}

func splitLocalToolNames(names []string) (pure, project []string, question, browser bool) {
	for _, name := range names {
		switch {
		case name == native.SessionToolBrowser:
			browser = true
		case name == native.SessionToolAskUser:
			question = true
		case native.IsProjectSessionTool(name) || native.IsDispatchSessionTool(name):
			project = append(project, name)
		default:
			pure = append(pure, name)
		}
	}
	return pure, project, question, browser
}

func (scope *localSessionTools) openPureEndpoint(ctx context.Context, names []string) (native.MCPServer, func(), error) {
	server := mcp.NewServer(&mcp.Implementation{Name: native.SessionToolsServerName, Version: "1"}, nil)
	for _, name := range names {
		scope.addTool(server, name)
	}
	return serveLocalSessionMCP(ctx, server, scope.request.TurnID, native.SessionToolsServerName, names)
}

func (scope *localSessionTools) openQuestionEndpoint(ctx context.Context) (native.MCPServer, func(), error) {
	const name = "skymythos-user-question"
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1"}, nil)
	scope.addQuestionTool(server)
	return serveLocalSessionMCP(ctx, server, scope.request.TurnID, name, nil)
}

func (scope *localSessionTools) addQuestionTool(server *mcp.Server) {
	server.AddTool(&mcp.Tool{Name: sessiontools.AskUserToolName, Description: sessiontools.AskUserDescription, InputSchema: json.RawMessage(sessiontools.AskUserInputSchema), OutputSchema: json.RawMessage(sessiontools.AskUserOutputSchema), Meta: mcp.Meta{"fusion.io/interaction": map[string]any{"kind": "user_question", "waitPolicy": "bounded", "timeoutSeconds": 3600}}}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil || request.Extra == nil {
			return nil, ErrInvalid
		}
		out, err := scope.askUser(ctx, request.Params.Arguments, request.Extra.Header.Get("X-Fusion-MCP-Request-ID"))
		if err != nil {
			return sessionToolError()
		}
		var value any
		if json.Unmarshal(out, &value) != nil {
			return nil, ErrInvalid
		}
		return &mcp.CallToolResult{StructuredContent: value, Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil
	})
}
