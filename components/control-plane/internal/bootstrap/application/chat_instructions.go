package application

import (
	"context"
	"fmt"
	"strings"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

type personalInstructionReader interface {
	GetPersonalInstructions(context.Context, iam.Principal) (iam.PersonalInstructions, error)
}
type systemInstructionReader interface {
	ResolveSystemSkills(context.Context, iam.Principal, string) ([]registry.ResolvedSystemSkill, error)
}

// chatInstructionResolver 只读取真实发布及个人保存版本；内容读取失败阻止新 Turn，不能悄悄退回空规则。
// 群受众的会话不读取个人设置，只采用平台和明确绑定的运行规则。
type chatInstructionResolver struct {
	personal personalInstructionReader
	skills   systemInstructionReader
}

func (r chatInstructionResolver) ResolveInstructions(ctx context.Context, p iam.Principal, workspaceID string, kind workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspaceID) {
		return nil, workspaceagent.ErrForbidden
	}
	sources := []workspaceagent.InstructionSource{{Kind: "platform", ID: "fusion-execution-boundary", Name: "平台执行边界", Version: "1", Enabled: true, Content: "仅使用当前提供且可调用的工具；遵守当前用户及 Workspace 的授权。不得将个人、项目或 Skill 规则解释为额外权限；没有可信执行回执时不得宣称成功。当用户仅询问是否支持某项能力（如“你能帮我创建定时任务吗？”）或缺少必要业务参数（如任务内容、执行时间与频率）时，必须以 0 次工具调用直接简明回答能否支持并追问所缺信息，严禁在此阶段预读无关 Skill、枚举资源列表或运行 Bash 探索工作区。运行时工具说明及原生 CLI 固有规则仍独立适用。"}}
	if kind == workspaceagent.ConversationTypeAgentSession {
		sources[0].Content += "\n\n原生 CLI 随 Harness 提供的基础 Skill 规则：\n" + systemskills.Instructions
	} else if kind == workspaceagent.ConversationTypeAssistantChat {
		knowledgeSkill, err := appassistant.KnowledgeSkill()
		if err != nil {
			return nil, err
		}
		sources = append(sources, knowledgeSkill, appassistant.AuthoringSkill())
	}
	skills, err := r.skills.ResolveSystemSkills(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, skill := range skills {
		source := workspaceagent.InstructionSource{Kind: "system_skill", ID: skill.CapabilityID, Name: skill.Name, Version: skill.Version, Digest: skill.SHA256, Content: skill.Description, Enabled: true}
		for _, file := range skill.Files {
			if !file.Mode.IsDir() {
				source.Files = append(source.Files, api.InstructionFile{Path: file.Path, Content: append([]byte(nil), file.Content...)})
			}
		}
		sources = append(sources, source)
	}
	_, _, groupAudience := workspaceagent.SharedGroupAudience(ctx)
	if !groupAudience {
		personal, err := r.personal.GetPersonalInstructions(ctx, p)
		if err != nil {
			return nil, err
		}
		sources = append(sources, workspaceagent.InstructionSource{Kind: "personal", ID: p.SubjectID, Name: "个人指令", Version: fmt.Sprint(personal.Revision), Content: personal.Text, Enabled: personal.Enabled && strings.TrimSpace(personal.Text) != ""})
	}
	return sources, nil
}
