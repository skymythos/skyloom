package chatbridge

import (
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type ThreadUsageFact struct {
	Sequence                  uint64   `json:"sequence"`
	Kind                      string   `json:"kind"`
	Scope                     string   `json:"scope,omitempty"`
	InputTokens               int      `json:"inputTokens"`
	OutputTokens              int      `json:"outputTokens"`
	ReasoningTokens           int      `json:"reasoningTokens"`
	CacheReadTokens           int      `json:"cacheReadTokens"`
	CacheWriteTokens          int      `json:"cacheWriteTokens"`
	ReportedCostUSD           *float64 `json:"reportedCostUsd,omitempty"`
	ReasoningIncludedInOutput bool     `json:"reasoningIncludedInOutput,omitempty"`
}

func ThreadExecutionUsage(events []workspaceagent.Event, turn string) (json.RawMessage, error) {
	facts := []ThreadUsageFact{}
	for _, event := range events {
		if event.TurnID != turn || event.Type != workspaceagent.EventAgentACP {
			continue
		}
		var value native.Event
		if err := json.Unmarshal(event.Data, &value); err != nil {
			return nil, err
		}
		switch value.Kind {
		case "usage", "completed", "failed":
			facts = append(facts, ThreadUsageFact{Sequence: value.Sequence, Kind: value.Kind, Scope: value.UsageScope, InputTokens: value.InputTokens, OutputTokens: value.OutputTokens, ReasoningTokens: value.ReasoningTokens, CacheReadTokens: value.CacheReadTokens, CacheWriteTokens: value.CacheWriteTokens, ReportedCostUSD: value.ReportedCostUSD, ReasoningIncludedInOutput: value.ReasoningIncludedInOutput})
		}
	}
	return json.Marshal(facts)
}
