package openapi

import api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"

// Execution 只暴露固定 HTTP 方法与路径，不包含认证或运行时参数。
func (e *Engine) Execution(name string) *api.ToolExecution {
	op, ok := e.operations[name]
	if !ok {
		return nil
	}
	return &api.ToolExecution{Type: "openapi", BaseURL: e.base.String(), Method: op.method, Path: op.path}
}
