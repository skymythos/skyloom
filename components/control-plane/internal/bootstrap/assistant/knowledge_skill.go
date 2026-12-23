package assistant

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

// assistantKnowledgeSkill 为内置助手冻结同一份知识查询方法，不依赖原生 CLI 的 skills 目录。
func KnowledgeSkill() (workspaceagent.InstructionSource, error) {
	bundle, ok := systemskills.Builtin("skymythos-kg-query")
	if !ok {
		return workspaceagent.InstructionSource{}, workspaceagent.ErrCapabilityUnavailable
	}
	source := workspaceagent.InstructionSource{
		Kind: "system_skill", ID: "builtin:skymythos-kg-query", Name: bundle.Name,
		Version: bundle.Version, Digest: bundle.Digest, Enabled: true,
		Content: "用户要求查询知识、查找文档或测试检索时，先读取本轮 skymythos-kg-query Skill，再使用已提供的 knowledge_recall 工具；页面使用说明不替代知识检索结果。",
	}
	for _, file := range bundle.Files {
		source.Files = append(source.Files, api.InstructionFile{Path: file.Path, Content: file.Content, Executable: file.Executable})
	}
	return source, nil
}
