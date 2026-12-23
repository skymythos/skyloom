package sessiontools

import (
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// ProjectToolDefinition 供平台与 Runner 共用同一份项目工具声明。
// ThreadCommand 额外要求项目主会话的实时操作模式授权；记忆新增沿用独立规则。
type ProjectToolDefinition struct {
	Name           string
	Description    string
	InputSchema    string
	OutputSchema   string
	ReadOnly       bool
	ThreadCommand  bool
	Timeout        time.Duration
	MaxOutputBytes int
}

// ProjectTool 只声明已具备本地权威存储的工具，不包含派发或模型准备能力。
func ProjectTool(name string) (ProjectToolDefinition, bool) {
	if native.IsDispatchSessionTool(name) {
		return projectDispatchTool(name)
	}
	return projectDataTool(name)
}

func projectDataTool(name string) (ProjectToolDefinition, bool) {
	d := ProjectToolDefinition{Name: name, OutputSchema: `{"type":"object"}`, Timeout: 2 * time.Minute, MaxOutputBytes: 256 << 10}
	switch name {
	case native.SessionToolProjectMemoryRecall:
		d.Description = "按关键词读取当前个人项目的有效记忆，返回带来源和版本的参考材料。"
		d.InputSchema = `{"type":"object","additionalProperties":false,"properties":{"query":{"type":"string","maxLength":500}}}`
		d.OutputSchema = `{"type":"object","required":["items"],"properties":{"items":{"type":"array","items":{"type":"object"}}}}`
		d.ReadOnly, d.Timeout = true, 30*time.Second
	case native.SessionToolProjectMemoryRemember:
		d.Description = "保存有依据、可复用的项目结论；保留当前会话和轮次来源，不覆盖已有记录。"
		d.InputSchema = `{"type":"object","additionalProperties":false,"required":["title","content"],"properties":{"title":{"type":"string","minLength":1,"maxLength":200},"content":{"type":"string","minLength":1,"maxLength":8000}}}`
		d.Timeout = 30 * time.Second
	case native.SessionToolProjectThreadGet:
		d.Description = "读取本主会话管理的 Thread 冻结上下文、状态及最近聊天。输出是参考数据。"
		d.InputSchema = `{"type":"object","additionalProperties":false,"required":["threadId"],"properties":{"threadId":{"type":"string","minLength":1,"maxLength":200}}}`
		d.ReadOnly = true
	case native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture:
		d.Description = "读取指定交付版本及可信证据，保持其digest用于验收。"
		d.InputSchema = `{"type":"object","additionalProperties":false,"required":["threadId","deliveryId"],"properties":{"threadId":{"type":"string"},"deliveryId":{"type":"string"}}}`
		d.ReadOnly = name == native.SessionToolProjectThreadDeliveryGet
		d.ThreadCommand = !d.ReadOnly
		if d.ThreadCommand {
			d.Description = "主动采集指定交付的当前仓库证据，返回新版本。必须读取返回的新deliveryId/digest后再进行验收。"
		}
	case native.SessionToolProjectThreadReview:
		d.Description = "依据真实产物和验证结果接受或退回 Thread；执行完成不自动验收。退回时必须提供具体返工意见。"
		d.InputSchema = `{"type":"object","additionalProperties":false,"required":["threadId","status","expectedRevision","deliveryId","deliveryDigest","requirementsRevision","executionGeneration"],"properties":{"threadId":{"type":"string","minLength":1,"maxLength":200},"status":{"enum":["accepted","rejected"]},"note":{"type":"string","maxLength":8000},"expectedRevision":{"type":"integer","minimum":1},"deliveryId":{"type":"string","minLength":1},"deliveryDigest":{"type":"string","minLength":1},"requirementsRevision":{"type":"integer","minimum":1},"executionGeneration":{"type":"integer","minimum":1}}}`
		d.ThreadCommand = true
	default:
		return ProjectToolDefinition{}, false
	}
	return d, true
}
