package gateway

import (
	"context"
	"maps"
	"slices"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OpenAPITools 只从文档生成声明，不解析个人参数、创建连接或获取 OAuth Token。
// 已保存的 Document 不产生网络请求；旧的 DocumentURL 只读取文档，不携带 API 凭据。
func (s *Service) OpenAPITools(ctx context.Context, q api.PreviewRequest) (api.Preview, error) {
	if q.Source.Type != "openapi" || invalidSource(q.Source) {
		return api.Preview{}, ErrInvalid
	}
	source := q.Source
	// 编译器按认证参数的名称排除模型入参，生成声明不需要这些参数的实际值。
	if source.ParameterBindings != nil {
		source.Query = maps.Clone(source.Query)
		if source.Query == nil {
			source.Query = map[string]string{}
		}
		for key := range source.ParameterBindings.Query {
			source.Query[key] = ""
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	source, err := s.normalizeDocument(ctx, source)
	if err != nil {
		return api.Preview{}, err
	}
	tools, err := s.sourceTools(ctx, source, nil)
	if err != nil {
		return api.Preview{}, err
	}
	tools = slices.DeleteFunc(tools, func(tool *mcp.Tool) bool { return tool != nil && !allows(source.AllowedTools, tool.Name) })
	result := api.Preview{}
	result.Tools, err = declaredTools(source, tools)
	return result, err
}
