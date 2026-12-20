package workspaceagent

import (
	"encoding/json"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func sandboxDiagnosticHistory(detail ConversationDetail, turnID, parentID string) (sandboxDiagnosticReceipt, []sandboxdiagnostic.Message, error) {
	available := availableSandboxDiagnostics(detail, turnID)
	parent, ok := available[parentID]
	if !ok {
		return parent, nil, ErrNotFound
	}
	var chain []sandboxDiagnosticReceipt
	seen := map[string]bool{}
	for id := parentID; id != "" && len(chain) < 6; {
		item, ok := available[id]
		if !ok || seen[id] || item.Target != parent.Target || item.ContextID != parent.ContextID {
			return parent, nil, ErrConflict
		}
		seen[id] = true
		chain = append(chain, item)
		id = item.ParentDelegationID
	}
	slices.Reverse(chain)
	history := make([]sandboxdiagnostic.Message, 0, len(chain)*2)
	for _, item := range chain {
		history = append(history, sandboxdiagnostic.Message{Role: "user", Text: item.Question}, sandboxdiagnostic.Message{Role: "assistant", Text: item.Text})
	}
	return parent, history, nil
}

// diagnosticHistoryTurns 仅返回已找到的当前轮次及之前轮次；未知轮次不能回退成全部历史。
func diagnosticHistoryTurns(turns []Turn, current string) map[string]bool {
	eligible := map[string]bool{}
	for _, turn := range turns {
		eligible[turn.ID] = true
		if turn.ID == current {
			return eligible
		}
	}
	return nil
}

func availableSandboxDiagnostics(detail ConversationDetail, turnID string) map[string]sandboxDiagnosticReceipt {
	eligible := diagnosticHistoryTurns(detail.Turns, turnID)
	available := map[string]sandboxDiagnosticReceipt{}
	for _, event := range detail.Events {
		if string(event.Type) != sandboxDiagnosticEvent || !eligible[event.TurnID] {
			continue
		}
		if detail.Conversation.ContextStartAt != nil && event.OccurredAt.Before(*detail.Conversation.ContextStartAt) {
			continue
		}
		var receipt sandboxDiagnosticReceipt
		if json.Unmarshal(event.Data, &receipt) == nil && receipt.Status == "completed" {
			available[receipt.DelegationID] = receipt
		}
	}
	return available
}
