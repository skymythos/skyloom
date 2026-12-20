package workspaceagent

import (
	"context"
	"errors"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// validateSubmissionReplay 为先查到和并发提交后查到的结果使用同一合同。
// 同键同输入返回 nil；引用、配置或身份不同时拒绝复用已保存的消息。
func (a *Application) validateConsoleSubmissionReplay(ctx context.Context, p identity.Principal, request SubmitTurnRequest, existing Acceptance, workModeExplicit bool) error {
	if request.ProjectRole == "main" && existing.Conversation.ProjectRole == "" {
		if roleErr := a.verifyLegacyProjectMainConversation(ctx, p, existing.Conversation); roleErr != nil {
			return mapReplayRoleError(roleErr)
		}
		request.ProjectRole = ""
	}
	if a != nil && a.turns != nil && existing.Conversation.ID != "" && existing.Turn.MCPSelection != nil && !sameMCPSelection(existing.Turn.MCPSelection, request.MCPSelection) {
		if detail, detailErr := a.turns.GetConversation(ctx, p.SubjectID, request.WorkspaceID, existing.Conversation.ID); detailErr == nil {
			if prior := turnsBeforeID(detail.Turns, existing.Turn.ID); len(prior) > 0 {
				request.MCPSelection = mergeConversationMCPSelection(prior, request.MCPSelection)
			}
		}
	}
	if err := validateSubmissionReplay(ctx, p.SubjectID, request, existing, workModeExplicit); err != nil {
		return err
	}
	if existing.Turn.Model.SubscriptionRevision != "" {
		target := request
		target.ConversationID = existing.Conversation.ID
		return a.authorizeSandboxSubscription(ctx, p, target, existing.Conversation, []Turn{existing.Turn})
	}
	if llmgateway.IsPersonalProviderGateway(existing.Turn.Model.GatewayID) {
		target := request
		target.ConversationID = existing.Conversation.ID
		target.ModelRef = &ModelRef{GatewayID: existing.Turn.Model.GatewayID, Model: existing.Turn.Model.LogicalModel}
		return a.authorizePersonalProviderTurn(ctx, p, target, existing.Conversation, []Turn{existing.Turn})
	}
	return nil
}

func validateSubmissionReplay(ctx context.Context, user string, request SubmitTurnRequest, existing Acceptance, workModeExplicit bool) error {
	if err := validateGroupPersonalModel(ctx, user, existing.Turn.Model); err != nil {
		return err
	}
	if !sameMessageReferenceID(existing.Message.MessageReference, request.ReferencedMessageID, request.RetryTurnID != "") ||
		!sameMCPSelection(existing.Turn.MCPSelection, request.MCPSelection) ||
		!sameThinking(existing.Turn.Thinking, request.Thinking) ||
		!matchesSharedGroupContext(ctx, existing.Turn.Instructions) ||
		!matchesEmployeeAssignment(existing.Turn.Instructions, request.EmployeeID) ||
		!replayMessageMatches(ctx, request, existing) ||
		!replayConfigurationMatches(request, existing, workModeExplicit) {
		return ErrIdempotencyConflict
	}
	return nil
}

func replayMessageMatches(ctx context.Context, q SubmitTurnRequest, existing Acceptance) bool {
	textMatches := existing.Message.Text == q.Text
	if collaborationContinuationBatchID(ctx) != "" {
		textMatches = existing.Turn.Text == q.Text && existing.Message.Role == "system" && existing.Message.Action == "collaboration_receipt"
	}
	if q.QuestionResponse != nil {
		textMatches = true
	}
	return textMatches && sameQuestionResponse(questionResponseFromAcceptance(existing), q.QuestionResponse) &&
		sameSkillReferences(existing.Message.SkillReferences, q.SkillReferences) &&
		assistantFeatureFromAcceptance(existing) == q.AssistantFeature && sameSubmissionRetry(ctx, existing, q.RetryTurnID)
}

func replayConfigurationMatches(q SubmitTurnRequest, existing Acceptance, workModeExplicit bool) bool {
	if (q.ModelSource == PersonalChatModelSource) != (existing.Turn.Model.Source == PersonalChatModelSource) {
		return false
	}
	mode := q.WorkMode
	if q.RetryTurnID != "" && !workModeExplicit {
		mode = normalizedWorkMode(existing.Turn.WorkMode)
	}
	c := existing.Conversation
	// PostgreSQL 返回当前会话，幂等校验必须使用接受事件冻结的模式。
	for _, event := range existing.Events {
		if mode := acceptedActionMode(event); mode != "" {
			c.ActionMode = mode
			break
		}
	}
	return replayConversationMatches(q, c) && mode == normalizedWorkMode(existing.Turn.WorkMode) &&
		sameRequestedModel(existing.Turn.Model, q.ModelRef) && sameRequestedDesignSession(existing.Turn.DesignSession, q.DesignSession)
}

func replayConversationMatches(q SubmitTurnRequest, c Conversation) bool {
	if q.ProjectRole != "" && c.ProjectRole != q.ProjectRole {
		return false
	}
	if (q.ConversationID == "" || q.ProjectID != "") && c.ProjectID != q.ProjectID {
		return false
	}
	return (q.ConversationID == "" || c.ID == q.ConversationID) && q.ConversationType == c.Type && replayConversationOptionsMatch(q, c)
}

func replayConversationOptionsMatch(q SubmitTurnRequest, c Conversation) bool {
	return (q.ActionMode == "" || q.ActionMode == c.ActionMode) &&
		(q.AgentBotID == "" || q.AgentBotID == c.AgentBotID) && (q.RuntimeID == "" || q.RuntimeID == c.RuntimeID)
}

func mapReplayRoleError(err error) error {
	if errors.Is(err, ErrConflict) {
		return ErrIdempotencyConflict
	}
	return err
}
