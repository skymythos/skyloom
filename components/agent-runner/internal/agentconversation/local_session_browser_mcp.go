package agentconversation

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"sync"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const browserUnavailable = "浏览器不可用或本会话尚未获得控制权限，请回到右侧浏览器开启本会话控制。"

func (scope *localSessionTools) openBrowserEndpoint(ctx context.Context) (native.MCPServer, func(), error) {
	const name = "fusion-browser"
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: sessiontools.BrowserToolName, Description: sessiontools.BrowserDescription, InputSchema: json.RawMessage(sessiontools.BrowserInputSchema), OutputSchema: json.RawMessage(sessiontools.BrowserOutputSchema)}, scope.callBrowser)
	release := func() {}
	if scope.server.browser != nil {
		if held := scope.server.browser.HoldAgent(scope.request.WorkspaceID, scope.request.ConversationID); held != nil {
			release = held
		}
	}
	endpoint, closeEndpoint, err := serveLocalSessionMCP(ctx, server, scope.request.TurnID, name, nil)
	if err != nil {
		release()
		return native.MCPServer{}, nil, err
	}
	var once sync.Once
	return endpoint, func() { once.Do(func() { closeEndpoint(); release() }) }, nil
}

func (scope *localSessionTools) callBrowser(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if request == nil || request.Params == nil {
		return nil, ErrInvalid
	}
	input, err := decodeBrowserInput(request.Params.Arguments)
	if err != nil {
		return browserFailure("浏览器操作参数无效。")
	}
	if err = scope.authorizeBrowser(ctx); err != nil {
		return browserFailure(browserUnavailable)
	}
	if scope.server.browser == nil {
		return browserFailure(browserUnavailable)
	}
	result, err := scope.server.browser.UseBrowserAuthorized(ctx, scope.request.WorkspaceID, scope.request.ConversationID, input, scope.authorizeBrowser)
	if err != nil {
		return browserFailure(browserUnavailable)
	}
	if input.Action != "screenshot" && !input.Screenshot {
		result.Screenshot, result.MIMEType = "", ""
	}
	return browserOutput(result)
}

func decodeBrowserInput(raw json.RawMessage) (sessiontools.BrowserInput, error) {
	var input sessiontools.BrowserInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return input, ErrInvalid
	}
	return input, sessiontools.ValidateBrowserInput(input)
}

func (scope *localSessionTools) authorizeBrowser(ctx context.Context) error {
	_, err := scope.authorizedTurn(ctx, native.SessionToolBrowser)
	return err
}

func browserFailure(message string) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}, nil
}

func browserOutput(result sessiontools.BrowserResult) (*mcp.CallToolResult, error) {
	var image []byte
	if result.Screenshot != "" {
		if len(result.Screenshot) > 12<<20 || (result.MIMEType != "image/png" && result.MIMEType != "image/jpeg") {
			return browserFailure("浏览器截图不可用。")
		}
		var err error
		image, err = base64.StdEncoding.DecodeString(result.Screenshot)
		if err != nil || len(image) == 0 {
			return browserFailure("浏览器截图不可用。")
		}
	}
	result.Screenshot = ""
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var structured any
	if err = json.Unmarshal(raw, &structured); err != nil {
		return nil, err
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(raw)}}
	if len(image) > 0 {
		content = append(content, &mcp.ImageContent{Data: image, MIMEType: result.MIMEType})
	}
	return &mcp.CallToolResult{StructuredContent: structured, Content: content}, nil
}
