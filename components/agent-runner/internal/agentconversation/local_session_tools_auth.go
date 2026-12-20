package agentconversation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sessionAuthorizationTransport struct {
	endpoint *url.URL
	headers  []native.HTTPHeader
}

const sessionAuthorizationTimeout = 10 * time.Second

func (t sessionAuthorizationTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != t.endpoint.Scheme || req.URL.Host != t.endpoint.Host || req.URL.Path != t.endpoint.Path || req.URL.RawQuery != t.endpoint.RawQuery {
		return nil, ErrForbidden
	}
	clone := req.Clone(req.Context())
	for _, header := range t.headers {
		clone.Header.Set(header.Name, header.Value)
	}
	return http.DefaultTransport.RoundTrip(clone)
}

func openSessionAuthorization(ctx context.Context, endpoint native.MCPServer) (*mcp.ClientSession, error) {
	u, err := url.Parse(endpoint.URL)
	if err != nil {
		return nil, ErrInvalid
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "skymythos-session-authorization", Version: "1"}, nil)
	connectCtx, cancel := context.WithTimeout(ctx, sessionAuthorizationTimeout)
	defer cancel()
	return client.Connect(connectCtx, &mcp.StreamableClientTransport{Endpoint: u.String(), DisableStandaloneSSE: true, MaxRetries: -1, HTTPClient: safehttp.NewWithTransport(sessionAuthorizationTransport{u, endpoint.Headers}, sessionAuthorizationTimeout, true)}, nil)
}

func authorizeSessionTool(ctx context.Context, client *mcp.ClientSession, name string) error {
	return authorizeSessionInteraction(ctx, client, native.SessionToolAuthorization{ToolName: name})
}

func authorizeSessionInteraction(ctx context.Context, client *mcp.ClientSession, input native.SessionToolAuthorization) error {
	ctx, cancel := context.WithTimeout(ctx, sessionAuthorizationTimeout)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: native.SessionToolsAuthorizeToolName, Arguments: input})
	if err != nil || result == nil || result.IsError || result.StructuredContent == nil {
		return ErrForbidden
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return ErrForbidden
	}
	var output struct {
		Allowed bool `json:"allowed"`
	}
	if json.Unmarshal(raw, &output) != nil || !output.Allowed {
		return ErrForbidden
	}
	return nil
}
