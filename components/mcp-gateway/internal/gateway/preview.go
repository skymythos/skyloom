package gateway

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/openapi"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Preview 只读取声明；不创建绑定、租约、OAuth 状态，也不执行工具。
func (s *Service) Preview(ctx context.Context, q api.PreviewRequest) (api.Preview, error) {
	if q.Source.Auth.Type != "none" && q.Source.Auth.Type != "header" && q.Source.Auth.Type != "query" {
		return api.Preview{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	source, err := s.normalize(ctx, q.Source)
	if err != nil {
		return api.Preview{}, err
	}
	tools, err := s.sourceTools(ctx, source, source.Headers)
	if err != nil {
		return api.Preview{}, err
	}
	tools = slices.DeleteFunc(tools, func(tool *mcp.Tool) bool { return tool != nil && !allows(source.AllowedTools, tool.Name) })
	result := api.Preview{}
	result.Tools, err = declaredTools(source, tools)
	if err == nil && source.Type == "openapi" {
		result.Source = &api.PreviewSource{Type: source.Type, URL: source.URL, Document: source.Document}
	}
	return result, err
}

func (s *Service) sourceTools(ctx context.Context, source api.Source, headers map[string]string) ([]*mcp.Tool, error) {
	if source.Type != "openapi" {
		return s.remoteTools(ctx, source, headers)
	}
	engine, err := openapi.Compile(source)
	if err != nil {
		return nil, ErrInvalid
	}
	return engine.Tools(), nil
}

func declaredTools(source api.Source, tools []*mcp.Tool) ([]api.Tool, error) {
	if err := validateTools(tools); err != nil {
		return nil, err
	}
	var engine *openapi.Engine
	if source.Type == "openapi" {
		var err error
		engine, err = openapi.Compile(source)
		if err != nil {
			return nil, ErrInvalid
		}
	}
	result := make([]api.Tool, 0, len(tools))
	for _, tool := range tools {
		raw, err := json.Marshal(tool)
		if err != nil {
			return nil, ErrUpstream
		}
		var item api.Tool
		if json.Unmarshal(raw, &item) != nil {
			return nil, ErrUpstream
		}
		item.Execution = &api.ToolExecution{Type: "remote_mcp", ToolName: item.Name}
		if engine != nil {
			item.Execution = engine.Execution(item.Name)
		}
		result = append(result, item)
	}
	return result, nil
}
