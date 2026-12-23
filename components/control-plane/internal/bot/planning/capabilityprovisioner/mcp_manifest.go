package capabilityprovisioner

import (
	"errors"
	"maps"
	"net/url"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	result := make(map[string]string, len(values))
	maps.Copy(result, values)
	return result
}

func hasDuplicates(values []string) bool {
	for index := 1; index < len(values); index++ {
		if values[index] == values[index-1] {
			return true
		}
	}
	return false
}

// parseRemoteMCPURL 按平台策略检查远端 MCP 地址；锁定的地址不带查询参数。
func parseRemoteMCPURL(policy mcpendpoint.Policy, value string) (*url.URL, error) {
	parsed, err := policy.Check(value)
	if err != nil || parsed.RawQuery != "" {
		return nil, errors.New("invalid remote MCP URL")
	}
	return parsed, nil
}
