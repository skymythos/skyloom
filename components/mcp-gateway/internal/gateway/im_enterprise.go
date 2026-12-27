package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func isEnterpriseIMSource(source api.Source) bool {
	if source.Auth.Type != api.AuthTypeBuiltinEnterpriseIM || source.Type != "remote_mcp" {
		return false
	}
	_, ok := api.BuiltinIMProviderFromURL(source.URL)
	return ok
}

func enterpriseIMToolDefinitions(provider string) []*mcp.Tool {
	switch provider {
	case "slack":
		return []*mcp.Tool{
			{Name: api.ToolSlackListFiles, Description: "List accessible Slack files using the user's personal enterprise authorization.", InputSchema: imListSchema()},
			{Name: api.ToolSlackReadDocument, Description: "Read text content of a Slack file by URL or file ID.", InputSchema: imReadSchema()},
			{Name: api.ToolSlackSendDirectMessage, Description: "Send a direct message via the configured Slack organization bot.", InputSchema: imSendDMSchema()},
		}
	case "dingtalk":
		return []*mcp.Tool{
			{Name: api.ToolDingTalkListWorkspaces, Description: "List accessible DingTalk document workspaces or nodes.", InputSchema: imListSchema()},
			{Name: api.ToolDingTalkReadDocument, Description: "Read Markdown content of a DingTalk document URL or node ID.", InputSchema: imReadSchema()},
			{Name: api.ToolDingTalkSendDirectMsg, Description: "Send a direct Markdown message via the configured DingTalk organization bot.", InputSchema: imSendDMSchema()},
		}
	case "wecom":
		return []*mcp.Tool{
			{Name: api.ToolWeComListSpaces, Description: "List accessible WeCom WeDrive spaces or files.", InputSchema: imListSchema()},
			{Name: api.ToolWeComReadDocument, Description: "Read content of a WeCom document URL or docid.", InputSchema: imReadSchema()},
			{Name: api.ToolWeComSendDirectMessage, Description: "Send a direct Markdown message via the configured WeCom app.", InputSchema: imSendDMSchema()},
		}
	default:
		return nil
	}
}

func imListSchema() groupToolSchema {
	return groupToolSchema{
		Type: "object",
		Properties: map[string]groupToolProperty{
			"parent_id": {Type: "string"},
			"cursor":    {Type: "string"},
		},
	}
}

func imReadSchema() groupToolSchema {
	return groupToolSchema{
		Type:     "object",
		Required: []string{"url"},
		Properties: map[string]groupToolProperty{
			"url": {Type: "string"},
		},
	}
}

func imSendDMSchema() groupToolSchema {
	return groupToolSchema{
		Type:     "object",
		Required: []string{"user_id", "text"},
		Properties: map[string]groupToolProperty{
			"user_id": {Type: "string"},
			"text":    {Type: "string"},
		},
	}
}

func discoverEnterpriseIMTools(ctx context.Context, s *Service, c connection, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	provider, ok := api.BuiltinIMProviderFromURL(c.Binding.Source.URL)
	if !ok {
		return nil, ErrInvalid
	}
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) {
		return nil, ErrForbidden
	}
	enterprise, err := s.enterpriseTools(ctx, c.Binding.AssetID)
	if err != nil {
		return nil, err
	}
	return sanitizeFilteredTools(enterpriseIMToolDefinitions(provider), c, enterprise, scopedTools)
}

func callEnterpriseIMTool(ctx context.Context, s *Service, c connection, name string, args json.RawMessage, scopedTools leaseToolScope) (*mcp.CallToolResult, error) {
	provider, ok := api.BuiltinIMProviderFromURL(c.Binding.Source.URL)
	if !ok || !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) || !allowed(c, name) || !scopedTools.allows(name) {
		return nil, ErrForbidden
	}
	if s.config.BuiltinURL == "" {
		return nil, ErrUpstream
	}
	canonicalArgs, hash, err := api.CanonicalToolCall(args)
	if err != nil {
		return nil, ErrInvalid
	}
	var managedCall *api.ManagedToolCall
	if scope := scopedTools.managed; scope != nil {
		managedCall = &api.ManagedToolCall{
			WorkspaceID: scope.WorkspaceID, SessionID: scope.SessionID, ServerName: scope.ServerName,
			ToolName: name, ArgumentsHash: hash, RequiresApproval: scope.Policy(name) == "ask",
		}
	}
	if err := s.authorizeEnterpriseTool(ctx, c.Binding.AssetID, name, managedCall); err != nil {
		return nil, err
	}
	return doEnterpriseIMHTTP(ctx, s.config, api.BuiltinIMRequest{
		Provider: provider, AssetID: c.Binding.AssetID, OwnerUserID: c.Binding.OwnerUserID,
		WorkspaceID: c.Binding.WorkspaceID, EnvironmentID: c.Binding.EnvironmentID,
		ToolName: name, Arguments: string(canonicalArgs), ManagedCall: managedCall,
	})
}

func buildEnterpriseIMRequest(ctx context.Context, cfg Config, payload api.BuiltinIMRequest) (*http.Request, error) {
	endpoint, err := url.Parse(cfg.BuiltinURL)
	if err != nil {
		return nil, ErrUpstream
	}
	endpoint.Path = api.BuiltinEnterpriseIMPath
	endpoint.RawQuery = ""
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("Authorization", "Bearer "+cfg.ManagementToken)
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func doEnterpriseIMHTTP(ctx context.Context, cfg Config, payload api.BuiltinIMRequest) (*mcp.CallToolResult, error) {
	req, err := buildEnterpriseIMRequest(ctx, cfg, payload)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 15 * time.Second, MaxResponseHeaderBytes: 64 << 10}
	defer transport.CloseIdleConnections()
	client := safehttp.NewWithTransport(transport, 15*time.Second, true)
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrUpstream
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrForbidden
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ErrUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, ErrUpstream
	}
	var out api.BuiltinIMResponse
	if json.Unmarshal(body, &out) != nil {
		return nil, ErrUpstream
	}
	return &mcp.CallToolResult{
		IsError: out.IsError || !out.OK,
		Content: []mcp.Content{&mcp.TextContent{Text: out.Text}},
	}, nil
}
