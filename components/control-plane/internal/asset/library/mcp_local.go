package assetlibrary

import (
	"errors"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// ErrLocalMCPDiscoveryUnsupported 表示本地定义只能在用户沙箱使用时发现工具。
var ErrLocalMCPDiscoveryUnsupported = errors.New("local_discovery_unsupported")

// validateLocalMCPSource 只校验发布定义；登记不启动命令、不下载包、不发现工具。
func validateLocalMCPSource(source api.Source) error {
	if localMCPHasRemoteFields(source) || strings.Contains(source.Command, "{{") {
		return ErrInvalid
	}
	if source.Auth.Type != "" && source.Auth.Type != "none" {
		return ErrInvalid
	}
	for _, arg := range source.Args {
		if strings.Contains(arg, "{{") {
			return ErrInvalid
		}
	}
	keys, err := localMCPEnvironmentKeys(source.Env)
	if err != nil || runnerv1.ValidateStdioCommand(source.Command, source.Args, keys) != nil {
		return ErrInvalid
	}
	return nil
}

func localMCPHasRemoteFields(source api.Source) bool {
	return source.URL != "" || source.Transport != "" || source.Document != "" || source.DocumentURL != "" || len(source.Headers) > 0 || len(source.Query) > 0 || source.Auth.OAuth != nil || source.AllowedTools != nil
}

func localMCPEnvironmentKeys(env map[string]string) ([]string, error) {
	keys := make([]string, 0, len(env))
	for key, value := range env {
		keys = append(keys, key)
		refs := artifacttemplateRefs(value)
		if len(refs) != 1 || !validMCPTemplateValue(value) || value != "{{"+refs[0]+"}}" {
			return nil, ErrInvalid
		}
	}
	return keys, nil
}
