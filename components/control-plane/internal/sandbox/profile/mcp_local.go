package environmentconfig

import (
	"encoding/json"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// localMCPRuntime 将已授权且已渲染的个人参数投影为原生配置，不调用共享 Gateway。
func localMCPRuntime(name string, source api.Source) (json.RawMessage, error) {
	if source.URL != "" || source.Transport != "" || source.Document != "" || source.DocumentURL != "" || len(source.Headers) > 0 || source.Auth.OAuth != nil {
		return nil, ErrInvalid
	}
	keys := make([]string, 0, len(source.Env))
	for key := range source.Env {
		keys = append(keys, key)
	}
	if name == "" || runnerv1.ValidateStdioCommand(source.Command, source.Args, keys) != nil {
		return nil, ErrInvalid
	}
	server := struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env,omitempty"`
	}{source.Command, source.Args, source.Env}
	return json.Marshal(map[string]any{"mcpServers": map[string]any{name: server}})
}
