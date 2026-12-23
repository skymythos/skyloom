package gateway

import (
	"context"
	"slices"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// ToolCatalog 保留发布与管理员边界，仅忽略个人选择以支持重新选择工具。
func (s *Service) ToolCatalog(ctx context.Context, q api.BindingRequest) (api.ToolCatalog, error) {
	prepared, err := s.Prepare(ctx, q)
	if err != nil {
		return api.ToolCatalog{}, err
	}
	c, _, err := s.load(ctx, prepared.ConnectionID)
	if err != nil {
		return api.ToolCatalog{}, err
	}
	result := api.ToolCatalog{ConnectionID: prepared.ConnectionID, AuthStatus: prepared.AuthStatus, AllowedTools: slices.Clone(c.PersonalAllowedTools)}
	c.PersonalAllowedTools = nil
	var scope leaseToolScope
	if q.ManagedScope != nil {
		scope = bindingLeaseScope(q)
	}
	tools, err := s.connectionToolsScoped(ctx, prepared.ConnectionID, c, scope)
	if err != nil {
		return api.ToolCatalog{}, err
	}
	result.Tools, err = declaredTools(c.Binding.Source, tools)
	return result, err
}

// SaveToolPolicy 只写个人范围；不会恢复管理员禁用状态或扩大管理员范围。
func (s *Service) SaveToolPolicy(ctx context.Context, q api.ToolPolicyRequest) (api.ToolPolicy, error) {
	if !validPersonalTools(q.AllowedTools) {
		return api.ToolPolicy{}, ErrInvalid
	}
	catalog, err := s.ToolCatalog(ctx, q.Binding)
	if err != nil {
		return api.ToolPolicy{}, err
	}
	names := make(map[string]bool, len(catalog.Tools))
	for _, tool := range catalog.Tools {
		names[tool.Name] = true
	}
	for _, name := range q.AllowedTools {
		if !names[name] {
			return api.ToolPolicy{}, ErrInvalid
		}
	}
	err = s.update(ctx, catalog.ConnectionID, func(c *connection) error {
		if !c.Enabled {
			return ErrForbidden
		}
		for _, name := range q.AllowedTools {
			if !allows(c.Binding.Source.AllowedTools, name) || !allows(c.AllowedTools, name) {
				return ErrForbidden
			}
		}
		c.PersonalAllowedTools = slices.Clone(q.AllowedTools)
		return nil
	}, false)
	return api.ToolPolicy{ConnectionID: catalog.ConnectionID, AuthStatus: catalog.AuthStatus, AllowedTools: slices.Clone(q.AllowedTools)}, err
}

func validPersonalTools(names []string) bool {
	if names == nil || len(names) > 1000 {
		return false
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !toolName.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}
