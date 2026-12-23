package workspaceagent

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type nativeAssistantOperationsResolver interface {
	ResolveNativeTurnTools(context.Context, iam.Principal, string, string, string, agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, string, error)
}

// localAssistantOperationTools 为个人 assistant 或明确点名的平台助手接入持久问答确认。
// 显式员工身份保存在 employee_assignment 冻结来源，不存在 Turn.EmployeeID 字段。
func (w *Worker) localAssistantOperationTools(ctx context.Context, p iam.Principal, run native.RunRequest, accepted api.Accept, turn Turn, askUser agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, string, error) {
	builtin := isPlatformAssistantAssignment(turn.Instructions)
	personalAssistant := accepted.Conversation.AgentBotID == "assistant" && matchesEmployeeAssignment(turn.Instructions, "")
	if localGroupExecution(ctx, turn) || !personalAssistant && !builtin {
		return nil, "", nil
	}
	resolver, ok := w.config.AssistantOperations.(nativeAssistantOperationsResolver)
	if !ok {
		if builtin {
			return nil, "", ErrCapabilityUnavailable
		}
		return nil, "", nil
	}
	return resolver.ResolveNativeTurnTools(ctx, p, run.WorkspaceID, run.ConversationID, run.TurnID, askUser)
}

// localGroupExecution 同时检查入口受众与冻结群标记；任一证明共享就收窄能力，
// 不能因后台执行丢失入口 context 而重新开放个人资源。
func localGroupExecution(ctx context.Context, turn Turn) bool {
	_, _, shared := SharedGroupAudience(ctx)
	return shared || hasGroupInstruction(turn.Instructions) || turn.PersonalMemorySnapshotID == SharedContextSnapshotID
}

// localCapabilitySkillTools 在共享群只读取已经冻结的公开系统 Skill 文件。
// system_skill 的生产者校验 publishedPublicSkill；selected_skill 可来自私人选择，
// 缺少群共享准入证明时不能通过只读工具取出。此工具不会安装或执行包内文件。
func localCapabilitySkillTools(ctx context.Context, turn Turn) ([]agentruntime.RuntimeTool, error) {
	if !localGroupExecution(ctx, turn) {
		return frozenSkillTools(turn)
	}
	snapshot := cloneInstructions(turn.Instructions)
	if snapshot == nil {
		return nil, nil
	}
	sources := make([]InstructionSource, 0, len(snapshot.Sources))
	for _, source := range snapshot.Sources {
		if source.Kind == "system_skill" {
			sources = append(sources, source)
		}
	}
	snapshot.Sources = sources
	turn.Instructions = snapshot
	return frozenSkillTools(turn)
}
