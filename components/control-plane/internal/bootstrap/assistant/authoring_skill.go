package assistant

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

// assistantAuthoringSkill 为平台助手冻结内置资源创建 SOP Skill，按需读取各类资源的创建引导规范。
func AuthoringSkill() workspaceagent.InstructionSource {
	bundle := systemskills.AuthoringSkill()
	source := workspaceagent.InstructionSource{
		Kind: "system_skill", ID: "builtin:skymythos-resource-authoring", Name: bundle.Name,
		Version: bundle.Version, Digest: bundle.Digest, Enabled: true,
		Content: "用户创建或修改 Employee、Managed Agent、Skill、Task Flow 或 Task Node 时，按需使用 system_skill_read__v1 读取本 Skill 的 SKILL.md 与 references/<kind>.md，依据完备度动态决定直接调用 prepare_resource_create__v1 还是使用 skymythos_ask_user__v1 追问关键缺失项。",
	}
	for _, file := range bundle.Files {
		source.Files = append(source.Files, api.InstructionFile{Path: file.Path, Content: file.Content, Executable: file.Executable})
	}
	return source
}
