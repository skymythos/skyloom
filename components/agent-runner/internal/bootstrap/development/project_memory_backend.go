package development

import (
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/projectmemoryconfig"
)

// ConfigureProjectMemoryBackend 从部署配置安装项目记忆 HTTP 后端；配置缺失时启动失败。
func ConfigureProjectMemoryBackend(store *agentconversation.Store) error {
	backend, err := projectmemoryconfig.FromEnvironment()
	if err != nil {
		return err
	}
	store.SetProjectMemoryBackend(backend)
	return nil
}
