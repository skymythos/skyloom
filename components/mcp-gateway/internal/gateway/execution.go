package gateway

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/openapi"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Discover 只读取声明，不调用工具；返回的目录按当前连接、市场策略、个人范围与实例租约取交集。
func (s *Service) Discover(ctx context.Context, request api.BindingRequest) (api.Discovery, error) {
	scoped := bindingLeaseScope(request)
	prepared, err := s.Prepare(ctx, request)
	if err != nil {
		return api.Discovery{}, err
	}
	tools, err := s.toolsScoped(withLarkDiscoverMode(ctx), prepared.ConnectionID, scoped)
	if err != nil {
		return api.Discovery{}, err
	}
	result := api.Discovery{ConnectionID: prepared.ConnectionID, AuthStatus: prepared.AuthStatus, Tools: []api.Tool{}}
	c, _, err := s.load(ctx, prepared.ConnectionID)
	if err != nil {
		return api.Discovery{}, err
	}
	result.Tools, err = declaredTools(c.Binding.Source, tools)
	return result, err
}

func (s *Service) tools(ctx context.Context, id string) ([]*mcp.Tool, error) {
	return s.toolsScoped(ctx, id, leaseToolScope{})
}

func (s *Service) toolsScoped(ctx context.Context, id string, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	c, _, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.connectionToolsScoped(ctx, id, c, scopedTools)
}

func (s *Service) connectionToolsScoped(ctx context.Context, id string, c connection, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	if isGroupCollabSource(c.Binding.Source) {
		return discoverGroupCollabTools(s.config, c, scopedTools)
	}
	if isEnterpriseIMSource(c.Binding.Source) {
		return discoverEnterpriseIMTools(ctx, s, c, scopedTools)
	}
	if isLarkEnterpriseSource(c.Binding.Source) {
		return discoverLarkTools(ctx, s.config, c, scopedTools)
	}
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) {
		return nil, ErrForbidden
	}
	enterprise, err := s.enterpriseTools(ctx, c.Binding.AssetID)
	if err != nil {
		return nil, err
	}
	headers, err := s.headers(ctx, id, c.Binding)
	if err != nil {
		return nil, err
	}
	tools, err := s.sourceTools(ctx, c.Binding.Source, headers)
	if err != nil {
		return nil, err
	}
	return sanitizeFilteredTools(tools, c, enterprise, scopedTools)
}

func sanitizeFilteredTools(tools []*mcp.Tool, c connection, enterprise enterprisePolicy, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	tools = slices.DeleteFunc(tools, func(tool *mcp.Tool) bool {
		return tool != nil && (!allowed(c, tool.Name) || !enterprise.allows(tool.Name) || !scopedTools.allows(tool.Name))
	})
	if err := validateTools(tools); err != nil {
		return nil, err
	}
	for index, tool := range tools {
		var err error
		tools[index], err = runtimeOutputTool(tool)
		if err != nil {
			return nil, err
		}
	}
	return tools, nil
}

// call 每次重新读取策略与 OAuth 授权，旧会话不能绕过新近的禁用或撤权。
// 网络失败可能发生在上游副作用之后，返回错误但不自动重试调用。
func (s *Service) call(ctx context.Context, id, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	return s.callScoped(ctx, id, name, args, leaseToolScope{})
}

func (s *Service) callScoped(ctx context.Context, id, name string, args json.RawMessage, scopedTools leaseToolScope) (*mcp.CallToolResult, error) {
	cPreview, _, loadErr := s.load(ctx, id)
	if loadErr == nil && isGroupCollabSource(cPreview.Binding.Source) {
		return callGroupCollabTool(ctx, s.config, cPreview, name, args, scopedTools)
	}
	if loadErr == nil && isEnterpriseIMSource(cPreview.Binding.Source) {
		return callEnterpriseIMTool(ctx, s, cPreview, name, args, scopedTools)
	}
	if loadErr == nil && isLarkEnterpriseSource(cPreview.Binding.Source) {
		return callLarkTool(ctx, s.config, cPreview, name, args, scopedTools)
	}
	c, headers, err := s.authorizeCallConnection(ctx, id, name, scopedTools)
	if err != nil {
		return nil, err
	}
	var managedCall *api.ManagedToolCall
	if scope := scopedTools.managed; scope != nil {
		canonical, hash, err := api.CanonicalToolCall(args)
		if err != nil {
			return nil, ErrInvalid
		}
		args = canonical
		managedCall = &api.ManagedToolCall{
			WorkspaceID:      scope.WorkspaceID,
			SessionID:        scope.SessionID,
			ServerName:       scope.ServerName,
			ToolName:         name,
			ArgumentsHash:    hash,
			RequiresApproval: scope.Policy(name) == "ask",
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if c.Binding.Source.Type == "openapi" {
		return s.callOpenAPITool(ctx, c, headers, name, args, managedCall)
	}
	session, err := s.remote(ctx, c.Binding.Source, headers)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	// SDK 从本会话的工具目录读取 x-mcp-header；GitHub 等上游会校验这些参数请求头。
	if _, err := listRemoteTools(ctx, session, nil); err != nil {
		return nil, err
	}
	if err := s.authorizeEnterpriseTool(ctx, c.Binding.AssetID, name, managedCall); err != nil {
		return nil, err
	}
	return session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
}

func (s *Service) authorizeCallConnection(ctx context.Context, id, name string, scopedTools leaseToolScope) (connection, map[string]string, error) {
	c, _, err := s.load(ctx, id)
	if err != nil {
		return connection{}, nil, err
	}
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) || !allowed(c, name) || !scopedTools.allows(name) {
		return connection{}, nil, ErrForbidden
	}
	if err := s.authorizeEnterpriseTool(ctx, c.Binding.AssetID, name, nil); err != nil {
		return connection{}, nil, err
	}
	headers, err := s.headers(ctx, id, c.Binding)
	if err != nil {
		return connection{}, nil, err
	}
	api.StripCallerIdentityHeaderMap(headers)
	if caller, ok := effectiveCallerIdentity(c.Binding, scopedTools); ok {
		signed, signErr := api.SignCallerIdentityHeaders(caller, s.config.SigningKey, s.config.Now())
		if signErr != nil {
			return connection{}, nil, ErrInvalid
		}
		maps.Copy(headers, signed)
	}
	return c, headers, nil
}

func effectiveCallerIdentity(binding api.BindingRequest, scopedTools leaseToolScope) (api.VerifiedCallerIdentity, bool) {
	if scopedTools.managed != nil && scopedTools.managed.CallerIdentity != nil {
		id := *scopedTools.managed.CallerIdentity
		if id.WorkspaceID == "" {
			id.WorkspaceID = scopedTools.managed.WorkspaceID
		}
		if id.SessionID == "" {
			id.SessionID = scopedTools.managed.SessionID
		}
		return id, id.Valid()
	}
	if scopedTools.caller != nil {
		id := *scopedTools.caller
		if id.WorkspaceID == "" {
			id.WorkspaceID = binding.WorkspaceID
		}
		return id, id.Valid()
	}
	if binding.OwnerUserID != "" {
		id := api.VerifiedCallerIdentity{
			ActorUserID: binding.OwnerUserID,
			WorkspaceID: binding.WorkspaceID,
		}
		return id, id.Valid()
	}
	return api.VerifiedCallerIdentity{}, false
}

func (s *Service) callOpenAPITool(ctx context.Context, c connection, headers map[string]string, name string, args json.RawMessage, managedCall *api.ManagedToolCall) (*mcp.CallToolResult, error) {
	engine, err := openapi.Compile(c.Binding.Source)
	if err != nil {
		return nil, ErrInvalid
	}
	if managedCall != nil {
		return engine.CallAuthorized(ctx, s.config.Client, headers, name, args, func(ctx context.Context) error {
			return s.authorizeEnterpriseTool(ctx, c.Binding.AssetID, name, managedCall)
		})
	}
	if err := s.authorizeEnterpriseTool(ctx, c.Binding.AssetID, name, nil); err != nil {
		return nil, err
	}
	return engine.Call(ctx, s.config.Client, headers, name, args)
}

func allowed(c connection, name string) bool {
	return allows(c.Binding.Source.AllowedTools, name) && allows(c.AllowedTools, name) && allows(c.PersonalAllowedTools, name)
}

func allows(names []string, name string) bool { return names == nil || slices.Contains(names, name) }

func (s *Service) remoteTools(ctx context.Context, source api.Source, headers map[string]string) ([]*mcp.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, tracker, err := s.remoteTracked(ctx, source, headers)
	if err != nil {
		return nil, classifyUpstream(err)
	}
	defer func() { _ = session.Close() }()
	return listRemoteTools(ctx, session, tracker)
}

func listRemoteTools(ctx context.Context, session *mcp.ClientSession, tracker *remoteDiagnostics) ([]*mcp.Tool, error) {
	tools := []*mcp.Tool{}
	cursor := ""
	seen := map[string]bool{}
	size := 0
	for range 32 {
		tracker.reset()
		page, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, tracker.failure(err)
		}
		raw, err := json.Marshal(page.Tools)
		if err != nil {
			return nil, &upstreamDiagnostic{code: "upstream_invalid_response"}
		}
		size += len(raw)
		tools = append(tools, page.Tools...)
		if len(tools) > 1000 || size > 2<<20 {
			return nil, &upstreamDiagnostic{code: "upstream_limit_exceeded"}
		}
		if page.NextCursor == "" {
			return tools, nil
		}
		if seen[page.NextCursor] {
			return nil, &upstreamDiagnostic{code: "upstream_invalid_response"}
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, &upstreamDiagnostic{code: "upstream_limit_exceeded"}
}
