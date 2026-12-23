package workspaceagent

import (
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func bindMainInputToActive(q *SubmitTurnRequest, detail ConversationDetail, conversation Conversation) error {
	active := mainInputActiveTurn(detail.Turns)
	if active == nil {
		return nil
	}
	if active.Model.Source == PersonalChatModelSource || q.ModelSource == PersonalChatModelSource {
		return ErrMainInputConfiguration
	}
	mainInputFrozenSkills(active, detail.Messages)
	if !agentruntime.SupportsActiveTurnInput(conversation.RuntimeID) {
		return ErrMainInputUnsupported
	}
	return bindMainInputConfiguration(q, *active, conversation)
}

// mainInputActiveTurn 优先沿实际运行中的 Turn，排队历史不能改变当前 steer 的冻结配置。
func mainInputActiveTurn(turns []Turn) *Turn {
	for index := range turns {
		if turns[index].Status == TurnRunning {
			return &turns[index]
		}
	}
	for index := range turns {
		if turns[index].Status == TurnQueued {
			return &turns[index]
		}
	}
	return nil
}

// 忙中输入只继承已有执行配置；明确变更须等下一空闲轮次，不能借补充消息切模型或扩权限。
// 当前 ActionMode 仍由原授权链及 Runner 的原生请求再次校验。
func bindMainInputConfiguration(q *SubmitTurnRequest, turn Turn, conversation Conversation) error {
	if !mainInputModelMatches(*q, turn, conversation) || !mainInputProcessingMatches(*q, turn, conversation) {
		return ErrMainInputConfiguration
	}
	if len(q.SkillReferences) > 0 && !sameSkillReferences(turn.SkillReferences, q.SkillReferences) {
		return ErrMainInputConfiguration
	}
	q.RuntimeID = conversation.RuntimeID
	q.ModelRef = &ModelRef{GatewayID: turn.Model.GatewayID, Model: turn.Model.LogicalModel}
	if llmgateway.IsPersonalProviderGateway(turn.Model.GatewayID) {
		q.activePersonalModel = turn.Model
	}
	q.Thinking, q.MCPSelection = cloneThinking(turn.Thinking), cloneMCPSelection(turn.MCPSelection)
	q.WorkMode = normalizedWorkMode(turn.WorkMode)
	return nil
}

func mainInputModelMatches(q SubmitTurnRequest, turn Turn, c Conversation) bool {
	return (q.RuntimeID == "" || q.RuntimeID == c.RuntimeID) && (q.ModelRef == nil || sameRequestedModel(turn.Model, q.ModelRef))
}

func mainInputProcessingMatches(q SubmitTurnRequest, turn Turn, c Conversation) bool {
	return (q.Thinking == nil || sameThinking(turn.Thinking, q.Thinking)) && (q.MCPSelection == nil || sameMCPSelection(turn.MCPSelection, q.MCPSelection)) && (q.WorkMode == "" || normalizedWorkMode(q.WorkMode) == normalizedWorkMode(turn.WorkMode)) && (q.ActionMode == "" || q.ActionMode == c.ActionMode)
}

func mainInputFrozenSkills(turn *Turn, messages []Message) {
	for _, message := range messages {
		if message.ID == turn.MessageID {
			turn.SkillReferences = cloneSkillReferences(message.SkillReferences)
			return
		}
	}
}
