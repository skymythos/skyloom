package assistant

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

// assistantPlatformDocsSkill 为平台助手冻结内置官方文档 Skill 元数据，正文按需从内嵌资产读取而不写入 Turn 快照。
func PlatformDocsSkill() workspaceagent.InstructionSource {
	meta := systemskills.PlatformDocsMeta()
	return workspaceagent.InstructionSource{
		Kind:    "system_skill",
		ID:      systemskills.PlatformDocsSkillID,
		Name:    meta.Name,
		Version: meta.Version,
		Digest:  meta.Digest,
		Enabled: true,
		Content: "用户询问 SkyMythos 平台功能、操作入口、IM/飞书/连接器接入、知识库、数字员工、Flow/WorkNode、私有化部署或故障排查时，优先使用 system_skill_read__v1 读取本 Skill 的 SKILL.md 目录，再按提问语言读取对应 zh/ 或 en/ 文档正文作答；切勿仅凭记忆编造配置路径、回调地址、环境变量或权限字段。",
	}
}
