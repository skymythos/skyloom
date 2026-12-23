package workspaceagent

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// assistantDelegationHistory 只重放当前会话、当前 Turn 之前的可信助手回执。
// 不接收模型提供的报告；最多续接最近六次问答，Context Reset 后不引用旧回执。
func assistantDelegationHistory(detail ConversationDetail, request PlatformAssistantDelegationRequest) (agentbotv1.PlatformAssistantReceipt, []agentruntime.RuntimeMessage, error) {
	receipt := request.Receipt
	if receipt.ParentDelegationID == "" {
		return receipt, nil, nil
	}
	available := assistantDelegationReceipts(detail, request.TurnID)
	parent, ok := available[receipt.ParentDelegationID]
	if !ok {
		return receipt, nil, ErrNotFound
	}
	if receipt.Target != nil && !reflect.DeepEqual(receipt.Target, parent.Target) {
		return receipt, nil, ErrConflict
	}
	receipt.Target = parent.Target
	var chain []agentbotv1.PlatformAssistantReceipt
	seen := map[string]bool{}
	for id := parent.DelegationID; id != "" && len(chain) < 6; {
		item, exists := available[id]
		if !exists || seen[id] {
			return receipt, nil, ErrConflict
		}
		seen[id] = true
		chain = append(chain, item)
		id = item.ParentDelegationID
	}
	slices.Reverse(chain)
	history := make([]agentruntime.RuntimeMessage, 0, len(chain)*2)
	for _, item := range chain {
		history = append(history, agentruntime.RuntimeMessage{Role: "user", Text: item.Question}, agentruntime.RuntimeMessage{Role: "assistant", Text: item.Report})
	}
	return receipt, history, nil
}

func assistantDelegationReceipts(detail ConversationDetail, turnID string) map[string]agentbotv1.PlatformAssistantReceipt {
	eligible := map[string]bool{}
	for _, turn := range detail.Turns {
		eligible[turn.ID] = true
		if turn.ID == turnID {
			break
		}
	}
	available := map[string]agentbotv1.PlatformAssistantReceipt{}
	for _, event := range detail.Events {
		if !eligibleAssistantDelegationEvent(detail.Conversation, event, eligible) {
			continue
		}
		var receipt agentbotv1.PlatformAssistantReceipt
		if json.Unmarshal(event.Data, &receipt) == nil && receipt.Valid() && receipt.Status != "running" {
			available[receipt.DelegationID] = receipt
		}
	}
	return available
}

func eligibleAssistantDelegationEvent(conversation Conversation, event Event, eligible map[string]bool) bool {
	if event.Type != EventType(agentbotv1.PlatformAssistantDelegationEventType) || !eligible[event.TurnID] {
		return false
	}
	return conversation.ContextStartAt == nil || !event.OccurredAt.Before(*conversation.ContextStartAt)
}
