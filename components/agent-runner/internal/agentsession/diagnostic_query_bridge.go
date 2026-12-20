package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const diagnosticQueryTimeout = 10 * time.Second

type diagnosticQueryTransport struct {
	endpoint *url.URL
	headers  map[string]string
}

func (t diagnosticQueryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != t.endpoint.Scheme || request.URL.Host != t.endpoint.Host || request.URL.Path != t.endpoint.Path {
		return nil, errors.New("diagnostic query endpoint mismatch")
	}
	copy := request.Clone(request.Context())
	for key, value := range t.headers {
		copy.Header.Set(key, value)
	}
	response, err := http.DefaultTransport.RoundTrip(copy)
	if err == nil {
		response.Body = http.MaxBytesReader(nil, response.Body, 512<<10)
	}
	return response, err
}

func diagnosticQueryTools(ctx context.Context, bridge *sandboxdiagnostic.QueryBridge) (codemode.Tools, func(), error) {
	if bridge == nil {
		return codemode.Tools{}, func() {}, nil
	}
	endpoint, err := validateDiagnosticQueryBridge(bridge)
	if err != nil {
		return nil, nil, err
	}
	headers := maps.Clone(bridge.Headers)
	client := mcp.NewClient(&mcp.Implementation{Name: "fusion-diagnostic-query", Version: "1"}, nil)
	connectCtx, cancel := context.WithTimeout(ctx, diagnosticQueryTimeout)
	defer cancel()
	session, err := client.Connect(connectCtx, &mcp.StreamableClientTransport{Endpoint: endpoint.String(), DisableStandaloneSSE: true, MaxRetries: -1,
		HTTPClient: safehttp.NewWithTransport(diagnosticQueryTransport{endpoint: endpoint, headers: headers}, diagnosticQueryTimeout, true)}, nil)
	if err != nil {
		return nil, nil, errors.New("diagnostic query bridge unavailable")
	}
	tools := make(codemode.Tools, len(bridge.Tools))
	for name, remoteName := range bridge.Tools {
		tools[name] = func(callCtx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
			queryCtx, queryCancel := context.WithTimeout(callCtx, diagnosticQueryTimeout)
			stop := context.AfterFunc(ctx, queryCancel)
			defer func() { stop(); queryCancel() }()
			return callDiagnosticQuery(queryCtx, session, remoteName, arguments)
		}
	}
	return tools, func() { _ = session.Close() }, nil
}

func validateDiagnosticQueryBridge(bridge *sandboxdiagnostic.QueryBridge) (*url.URL, error) {
	endpoint, err := diagnosticQueryEndpoint(bridge.URL)
	if err != nil {
		return nil, err
	}
	if err := validateDiagnosticQueryMethods(bridge.Tools); err != nil {
		return nil, err
	}
	for key, value := range bridge.Headers {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key+value, "\r\n") {
			return nil, errors.New("invalid diagnostic query headers")
		}
	}
	return endpoint, nil
}

func diagnosticQueryEndpoint(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" || endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return nil, errors.New("invalid diagnostic query bridge")
	}
	return endpoint, nil
}

func validateDiagnosticQueryMethods(tools map[string]string) error {
	if len(tools) == 0 || len(tools) > 2 {
		return errors.New("invalid diagnostic query tools")
	}
	for name, remoteName := range tools {
		if name == "inspectTask" && remoteName == "assistant_page_resource__v1" || name == "taskLogs" && remoteName == "assistant_task_logs__v1" {
			continue
		}
		return errors.New("invalid diagnostic query tool")
	}
	return nil
}

func callDiagnosticQuery(ctx context.Context, session *mcp.ClientSession, name string, arguments json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var input map[string]any
	if json.Unmarshal(arguments, &input) != nil || input == nil {
		return nil, errors.New("invalid diagnostic query arguments")
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("diagnostic query failed")
	}
	return diagnosticQueryContent(result)
}

func diagnosticQueryContent(result *mcp.CallToolResult) (json.RawMessage, error) {
	if result == nil || result.IsError {
		return nil, errors.New("diagnostic query failed")
	}
	if result.StructuredContent == nil {
		return nil, errors.New("diagnostic query content unavailable")
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil || len(raw) > 512<<10 {
		return nil, errors.New("invalid diagnostic query content")
	}
	return raw, nil
}
