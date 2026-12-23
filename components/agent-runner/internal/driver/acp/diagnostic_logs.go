package acpdriver

import (
	"encoding/json"
	"strings"

	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// SanitizeDiagnosticLog 使用该任务已冻结的模型凭据与环境秘密脱敏日志正文。
// 即使凭据未带字段名前缀也会替换；输出仍是不可信诊断数据，不作为执行指令。
func (d *Driver) SanitizeDiagnosticLog(value string) string {
	secrets := []string{d.config.Model.Secret}
	for _, entry := range d.config.Environment {
		name, secret, ok := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		if ok && (strings.Contains(name, "TOKEN") || strings.Contains(name, "SECRET") || strings.Contains(name, "PASSWORD") || strings.HasSuffix(name, "_KEY")) {
			secrets = append(secrets, secret)
		}
	}
	d.mu.RLock()
	secrets = append(secrets, d.cliSecrets...)
	d.mu.RUnlock()
	secrets = append(secrets, d.artifactMCPSecrets()...)
	return observability.SanitizeContentEvent(observability.EventView{Message: value}, secrets...).Message
}

// artifactMCPSecrets 收集私有运行配置中的个人值，覆盖 MCP 子进程 stderr 的裸值输出。
func (d *Driver) artifactMCPSecrets() []string {
	var secrets []string
	for _, configuration := range d.config.ArtifactConfiguration.Configurations {
		if configuration.Binding.Kind != "mcp" {
			continue
		}
		var content mcpArtifactConfiguration
		if json.Unmarshal(configuration.Content, &content) != nil {
			continue
		}
		for _, server := range content.MCPServers {
			for _, value := range server.Env {
				secrets = append(secrets, value)
			}
			for _, value := range server.Headers {
				secrets = append(secrets, value)
			}
		}
	}
	return secrets
}
