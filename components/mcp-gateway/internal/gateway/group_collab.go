package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type groupToolSchema struct {
	Type                 string                       `json:"type"`
	Required             []string                     `json:"required,omitempty"`
	Properties           map[string]groupToolProperty `json:"properties"`
	AdditionalProperties bool                         `json:"additionalProperties"`
}

type groupToolProperty struct {
	Type                 string                       `json:"type"`
	Enum                 []string                     `json:"enum,omitempty"`
	Items                *groupToolProperty           `json:"items,omitempty"`
	Properties           map[string]groupToolProperty `json:"properties,omitempty"`
	AdditionalProperties *bool                        `json:"additionalProperties,omitempty"`
}

func isGroupCollabSource(source api.Source) bool {
	return source.Auth.Type == api.AuthTypeBuiltinGroupCollab && source.Type == "remote_mcp"
}

func groupCollabToolDefinitions() []*mcp.Tool {
	return []*mcp.Tool{
		{
			Name:        api.ToolGroupRosterList,
			Description: "List active resident agents in the current IM group chat.",
			InputSchema: groupToolSchema{Type: "object", Properties: map[string]groupToolProperty{}},
		},
		{
			Name:        api.ToolGroupDelegateTask,
			Description: "Asynchronously delegate a task to another active resident Managed Agent in the same IM group.",
			InputSchema: groupDelegateTaskSchema(),
		},
		{
			Name:        api.ToolGroupDelegationStatus,
			Description: "Query execution status and result summary of an asynchronous group delegation.",
			InputSchema: groupToolSchema{
				Type:       "object",
				Required:   []string{"delegation_id"},
				Properties: map[string]groupToolProperty{"delegation_id": {Type: "string"}},
			},
		},
		{
			Name:        api.ToolGroupSchedulePropose,
			Description: "Create a group scheduled task proposal requiring confirmation by a Group Admin or Workspace Admin.",
			InputSchema: groupScheduleProposeSchema(),
		},
		{
			Name:        api.ToolGroupScheduleStageMemory,
			Description: "Stage a group memory conclusion during an authorized scheduled run to be committed after IM delivery.",
			InputSchema: groupToolSchema{
				Type:     "object",
				Required: []string{"title", "body"},
				Properties: map[string]groupToolProperty{
					"title":           {Type: "string"},
					"body":            {Type: "string"},
					"idempotency_key": {Type: "string"},
				},
			},
		},
	}
}

func groupDelegateTaskSchema() groupToolSchema {
	return groupToolSchema{
		Type:     "object",
		Required: []string{"to_agent_id", "task_summary"},
		Properties: map[string]groupToolProperty{
			"to_workspace_id":      {Type: "string"},
			"to_agent_id":          {Type: "string"},
			"task_summary":         {Type: "string"},
			"context_message_seqs": {Type: "array", Items: &groupToolProperty{Type: "integer"}},
		},
	}
}

func groupScheduleProposeSchema() groupToolSchema {
	disallowExtra := false
	return groupToolSchema{
		Type:     "object",
		Required: []string{"operation", "payload"},
		Properties: map[string]groupToolProperty{
			"operation":          {Type: "string", Enum: []string{"create", "update", "pause", "resume", "delete"}},
			"target_schedule_id": {Type: "string"},
			"target_agent_kind":  {Type: "string", Enum: []string{"managed_agent", "platform_bot"}},
			"target_agent_id":    {Type: "string"},
			"payload": {
				Type:                 "object",
				AdditionalProperties: &disallowExtra,
				Properties: map[string]groupToolProperty{
					"name":             {Type: "string"},
					"cronExpr":         {Type: "string"},
					"timezone":         {Type: "string"},
					"prompt":           {Type: "string"},
					"sessionMode":      {Type: "string", Enum: []string{"fresh", "thread"}},
					"overlapPolicy":    {Type: "string", Enum: []string{"skip", "queue_one"}},
					"graceSeconds":     {Type: "integer"},
					"allowMemoryWrite": {Type: "boolean"},
				},
			},
		},
	}
}

func discoverGroupCollabTools(cfg Config, c connection, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	if cfg.BuiltinURL == "" {
		return nil, ErrUpstream
	}
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) {
		return nil, ErrForbidden
	}
	return sanitizeFilteredTools(groupCollabToolDefinitions(), c, enterprisePolicy{}, scopedTools)
}

func callGroupCollabTool(ctx context.Context, cfg Config, c connection, name string, args json.RawMessage, scopedTools leaseToolScope) (*mcp.CallToolResult, error) {
	if cfg.BuiltinURL == "" {
		return nil, ErrUpstream
	}
	groupScope, err := authorizeGroupCollabCall(c, name, scopedTools)
	if err != nil {
		return nil, err
	}
	canonicalArgs, _, err := api.CanonicalToolCall(args)
	if err != nil {
		return nil, ErrInvalid
	}
	httpReq, err := prepareGroupCollabHTTPRequest(ctx, cfg, groupScope, name, canonicalArgs)
	if err != nil {
		return nil, err
	}
	return doGroupCollabHTTPRequest(httpReq)
}

func authorizeGroupCollabCall(c connection, name string, scopedTools leaseToolScope) (api.GroupRuntimeScope, error) {
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) || !allowed(c, name) || !scopedTools.allows(name) {
		return api.GroupRuntimeScope{}, ErrForbidden
	}
	if scopedTools.managed == nil || scopedTools.managed.GroupRuntimeScope == nil || !scopedTools.managed.GroupRuntimeScope.Valid() {
		return api.GroupRuntimeScope{}, ErrForbidden
	}
	scope := *scopedTools.managed.GroupRuntimeScope
	if scope.WorkspaceID != c.Binding.WorkspaceID {
		return api.GroupRuntimeScope{}, ErrForbidden
	}
	return scope, nil
}

func prepareGroupCollabHTTPRequest(ctx context.Context, cfg Config, scope api.GroupRuntimeScope, name string, args json.RawMessage) (*http.Request, error) {
	method, targetPath, reqBody, err := buildGroupCollabUpstreamRequest(name, args)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(cfg.BuiltinURL)
	if err != nil {
		return nil, ErrUpstream
	}
	endpoint.Path = targetPath
	endpoint.RawQuery = ""
	encodedScope, err := api.EncodeGroupRuntimeScopeHeader(scope)
	if err != nil {
		return nil, ErrForbidden
	}
	var bodyReader io.Reader
	if len(reqBody) > 0 {
		bodyReader = bytes.NewReader(reqBody)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bodyReader)
	if err != nil {
		return nil, ErrUpstream
	}
	httpReq.Header.Set("Authorization", "Bearer "+cfg.ManagementToken)
	httpReq.Header.Set(api.GroupRuntimeScopeHeader, encodedScope)
	if len(reqBody) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	return httpReq, nil
}

func doGroupCollabHTTPRequest(httpReq *http.Request) (*mcp.CallToolResult, error) {
	transport := &http.Transport{
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer transport.CloseIdleConnections()
	client := safehttp.NewWithTransport(transport, 10*time.Second, true)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, ErrUpstream
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			return
		}
	}()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, ErrUpstream
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrAuthorization
	}
	if resp.StatusCode >= 500 {
		return nil, ErrUpstream
	}
	text := strings.TrimSpace(string(respBody))
	if text == "" {
		text = "{}"
	}
	return &mcp.CallToolResult{
		IsError: resp.StatusCode >= 400,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil
}

func buildGroupCollabUpstreamRequest(name string, args json.RawMessage) (string, string, []byte, error) {
	switch name {
	case api.ToolGroupRosterList:
		return http.MethodGet, api.BuiltinGroupRosterPath, nil, nil
	case api.ToolGroupDelegateTask:
		return http.MethodPost, api.BuiltinGroupDelegationsPath, args, nil
	case api.ToolGroupDelegationStatus:
		var parsed struct {
			DelegationID string `json:"delegation_id"`
		}
		if err := json.Unmarshal(args, &parsed); err != nil {
			return "", "", nil, ErrInvalid
		}
		id := strings.TrimSpace(parsed.DelegationID)
		if id == "" || strings.ContainsAny(id, "/\\?#\x00") {
			return "", "", nil, ErrInvalid
		}
		return http.MethodGet, api.BuiltinGroupDelegationsPath + "/" + url.PathEscape(id), nil, nil
	case api.ToolGroupSchedulePropose:
		return http.MethodPost, api.BuiltinGroupScheduleProposalsPath, args, nil
	case api.ToolGroupScheduleStageMemory:
		return http.MethodPost, api.BuiltinGroupStagedMemoriesPath, args, nil
	default:
		return "", "", nil, ErrForbidden
	}
}
