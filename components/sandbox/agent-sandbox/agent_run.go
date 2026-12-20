package agentsandbox

import (
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// Handle.Properties 中 agent-run Sandbox 的键。List 从标签填入它们，所以控制面重启后
// 能找到每个 Run 的 Sandbox，并删除它的访问 Service。
const (
	AgentRunIDProperty          = "agentRunId"
	AgentRunIncarnationProperty = "agentRunIncarnation"
)

// withAgentRun 为 agent-run Sandbox 的 Handle 加上 Run、实例和访问 Service 属性。其他 Handle 不变。
func withAgentRun(handle sandbox.Handle, labels map[string]string) sandbox.Handle {
	if labels[kubeworkload.PurposeLabel] != string(sandbox.PurposeAgentRun) || labels[kubeworkload.RunIDLabel] == "" {
		return handle
	}
	handle.Properties[AgentRunIDProperty] = labels[kubeworkload.RunIDLabel]
	handle.Properties[AgentRunIncarnationProperty] = labels[kubeworkload.IncarnationLabel]
	handle.Properties["accessService"] = "true"
	return handle
}
