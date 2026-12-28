package workspaceagent

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// appendPlatformAssistantInvoke 只恢复本轮 resolver 返回的受确认保护的平台操作入口。
func appendPlatformAssistantInvoke(tools, operations []agentruntime.RuntimeTool) []agentruntime.RuntimeTool {
	for _, tool := range operations {
		if tool.Definition().ProviderName() == "platform_operation_invoke__v1" {
			return append(tools, tool)
		}
	}
	return tools
}

// PlatformAssistantEmployeeID 是会话中内置平台助手的保留身份，不对应员工目录记录。
const PlatformAssistantEmployeeID = api.PlatformAssistantEmployeeID

func platformAssistantAssignment() EmployeeAssignment {
	return EmployeeAssignment{Root: true, Source: InstructionSource{
		Kind: "employee_assignment", ID: PlatformAssistantEmployeeID, Name: "平台助手", Version: "1", Enabled: true,
		Content: "你是平台助手，本轮直接在当前会话协助创建和配置 Task Flow、Task Node、Employee、Automations、Knowledge 和 能力市场（Capabilities）。依据当前请求、历史和草稿完备度动态判断：信息足够时直接调用 prepare_resource_create__v1 准备可编辑候选（包含复杂任务需通过 parentDraftId 拆出的配套 Skill/WorkNode 子草稿）；存在关键歧义时使用 skymythos_ask_user__v1 一次聚焦追问并提供具体建议项；用户跳过追问（decline）时按已确认信息与安全默认值直接生成首版草稿；用户取消（cancel）时等待新输入。根据会话当前草稿上下文提供 draftId、source 和 baseRevision；Employee 能力引用先从真实目录核验，绝不编造。Automation 和 Knowledge 使用真实平台操作工具。保留工具确认流程，绝不在用户确认前声称已创建或已发布，依据实际回执区分草稿、发布和执行结果。",
	}}
}

func isPlatformAssistantAssignment(snapshot *InstructionSnapshot) bool {
	_, ok := api.PlatformAssistantAssignment(snapshot)
	return ok
}

func builtinEmployeeObservations(principal identity.Principal, conversation Conversation, turns []Turn) []BuiltinEmployeeObservation {
	if principal.SubjectID == "" || conversation.UserID != principal.SubjectID || !principal.CanAccessWorkspace(conversation.WorkspaceID) {
		return nil
	}
	var latest *Turn
	for i := range turns {
		turn := &turns[i]
		if !validBuiltinObservation(turn, principal.SubjectID, conversation) {
			continue
		}
		if newerBuiltinObservation(turn, latest) {
			latest = turn
		}
	}
	if latest == nil {
		return nil
	}
	return []BuiltinEmployeeObservation{{EmployeeID: PlatformAssistantEmployeeID, TurnID: latest.ID, Status: string(latest.Status), CreatedAt: latest.CreatedAt, UpdatedAt: latest.UpdatedAt}}
}

func newerBuiltinObservation(turn, latest *Turn) bool {
	return latest == nil || turn.CreatedAt.After(latest.CreatedAt) || turn.CreatedAt.Equal(latest.CreatedAt) && turn.ID > latest.ID
}

func validBuiltinObservation(turn *Turn, user string, conversation Conversation) bool {
	return turn.UserID == user && turn.WorkspaceID == conversation.WorkspaceID && turn.ConversationID == conversation.ID && turn.ID != "" && !turn.CreatedAt.IsZero() && isPlatformAssistantAssignment(turn.Instructions)
}

func (a *Application) resolveTurnEmployeeAssignment(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (EmployeeAssignment, error) {
	if request.EmployeeID != PlatformAssistantEmployeeID {
		return a.resolveEmployeeAssignment(ctx, principal, request)
	}
	if request.ConversationType != ConversationTypeAgentSession {
		return EmployeeAssignment{}, ErrCapabilityUnavailable
	}
	if _, _, shared := SharedGroupAudience(ctx); shared {
		return EmployeeAssignment{}, ErrForbidden
	}
	return platformAssistantAssignment(), nil
}

// restorePlatformAssistantRetry 从授权的原会话恢复失败轮的收件人，避免重试降为 SkyBot。
func (a *Application) restorePlatformAssistantRetry(ctx context.Context, principal identity.Principal, request *SubmitTurnRequest) error {
	if request.RetryTurnID == "" || request.ConversationID == "" {
		return nil
	}
	detail, err := a.getConversationWithFallback(ctx, principal, request.WorkspaceID, request.ConversationID, true, func() (ConversationDetail, error) {
		return a.turns.GetConversationState(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	})
	if err != nil {
		if errors.Is(err, ErrAgentServerUnavailable) || errors.Is(err, ErrSandboxWaking) {
			if deferTurn, _, _ := a.shouldDeferForColdSandbox(ctx, principal, *request); deferTurn {
				return nil
			}
		}
		return err
	}
	for _, turn := range detail.Turns {
		if turn.ID != request.RetryTurnID {
			continue
		}
		if !isPlatformAssistantAssignment(turn.Instructions) {
			if request.EmployeeID == PlatformAssistantEmployeeID {
				return ErrConflict
			}
			break
		}
		if request.EmployeeID != "" && request.EmployeeID != PlatformAssistantEmployeeID {
			return ErrConflict
		}
		request.EmployeeID = PlatformAssistantEmployeeID
		break
	}
	return nil
}
