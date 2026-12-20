package sessiontools

import (
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"time"
)

func projectDispatchTool(name string) (ProjectToolDefinition, bool) {
	definition := ProjectToolDefinition{Name: name, OutputSchema: `{"type":"object"}`, Timeout: 2 * time.Minute, MaxOutputBytes: 256 << 10}
	switch name {
	case native.SessionToolProjectThreadDispatch:
		definition.Description = "可靠登记独立工作并由本地队列调度；pending不代表已经执行。新Thread省略runtimeId和modelRef时按所选模型自动选择兼容运行器；仅在用户明确指定CLI时传入runtimeId，仅在明确指定模型时传入modelRef。相同workItemId与operationRevision重试复用，返工递增版本并复用原Thread；依赖必须绑定真实上游版本。逐项确认模式只生成待用户批准提案。仓库参数无效或模型与运行器不兼容时返回status=rejected，表示没有登记派发；修正参数后可复用原workItemId重试。"
		definition.InputSchema = `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","objective","acceptanceCriteria"],"properties":{"workItemId":{"type":"string","minLength":1,"maxLength":200},"operationRevision":{"type":"integer","minimum":1},"expectedRevision":{"type":"integer","minimum":0},"title":{"type":"string"},"objective":{"type":"string"},"context":{"type":"string"},"acceptanceCriteria":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string","minLength":1,"maxLength":8000}},"repositories":{"type":"array","description":"项目实际 checkout 的完整相对路径，例如 repo-id/skills；从 project_repositories__v1 获取，不传仓库 ID 或父目录。省略继承项目关联仓库，空数组不选仓库。","items":{"type":"string"}},"runtimeId":{"enum":["pi","claude","codex","deepseek","qwen"]},"modelRef":{"type":"object","properties":{"gatewayId":{"type":"string"},"model":{"type":"string"}},"required":["gatewayId","model"],"additionalProperties":false},"priority":{"type":"integer","minimum":0,"maximum":100},"dependencies":{"type":"array","maxItems":64,"items":{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","requirementsRevision","condition"],"properties":{"workItemId":{"type":"string"},"operationRevision":{"type":"integer","minimum":1},"requirementsRevision":{"type":"integer","minimum":1},"condition":{"enum":["execution_succeeded","delivery_accepted"]},"inheritBaseline":{"type":"boolean"}}}},"existingThreadId":{"type":"string"}}}`
	case native.SessionToolProjectThreadDispatchGet:
		definition.Description = "查询当前主会话中的稳定业务派发。"
		definition.InputSchema = `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision"],"properties":{"workItemId":{"type":"string"},"operationRevision":{"type":"integer","minimum":1}}}`
		definition.ReadOnly = true
	case native.SessionToolProjectThreadDispatchStop:
		definition.Description = "请求停止原工作项的后台执行；先从dispatch_get读取当前revision与requestSha256。返回cancel_requested不表示进程已经退出，最终状态由后台回执确认。"
		definition.InputSchema = `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","expectedRevision","requestSha256"],"properties":{"workItemId":{"type":"string","minLength":1,"maxLength":200},"operationRevision":{"type":"integer","minimum":1},"expectedRevision":{"type":"integer","minimum":1},"requestSha256":{"type":"string","minLength":1,"maxLength":128}}}`
		definition.ThreadCommand = true
	default:
		return ProjectToolDefinition{}, false
	}
	return definition, true
}
