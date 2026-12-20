package v1alpha1

import (
	"fmt"
	"strings"
)

// ValidateLocalCLIEnvironment 拒绝 WorkNode 覆盖机器拥有的 CLI 配置与凭据来源。
// 例如 ANTHROPIC_BASE_URL 或 CODEX_HOME 返回错误，GOPROXY 和 XDG_CACHE_HOME
// 保持可用；机器进程已经继承的用户配置不经过此限制，也不会被清空。
func ValidateLocalCLIEnvironment(variables []EnvironmentVariable) error {
	for _, variable := range variables {
		name := strings.ToUpper(variable.Name)
		reserved := false
		switch name {
		case "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "XDG_CONFIG_HOME", "PI_CODING_AGENT_DIR", "INITIAL_AGENT_MODE":
			reserved = true
		}
		for _, prefix := range []string{"CODEX_", "CLAUDE_", "ANTHROPIC_", "OPENAI_", "FUSION_LLM_GATEWAY_", "FUSION_PI_", "PI_"} {
			reserved = reserved || strings.HasPrefix(name, prefix)
		}
		if reserved {
			return fmt.Errorf("local CLI stage cannot override machine-owned environment variable %q", variable.Name)
		}
	}
	return nil
}
