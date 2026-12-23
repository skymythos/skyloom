package acpbot

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func (c *Client) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	observer := c.current()
	if observer == nil {
		return nil
	}
	if handled, err := c.dispatchSteeringUpdate(n, observer); handled {
		return err
	}
	ev, err := c.event(c.turn(observer), n.Update)
	if err != nil {
		return err
	}
	if ev.Kind == "" {
		return nil
	}
	if ev.Kind == "configuration" {
		if observer.Ready == nil || !observer.Ready() {
			return nil
		}
		ev.Configuration = c.configuration.Public(c.runtimeID)
	}
	return observer.Emit(ev)
}

func (c *Client) event(at *turnState, u acp.SessionUpdate) (agentbotv1.Event, error) {
	switch {
	case u.UsageUpdate != nil:
		return usageEvent(u.UsageUpdate), nil
	case u.AgentMessageChunk != nil:
		return textEvent("message", u.AgentMessageChunk.Content), nil
	case u.AgentThoughtChunk != nil:
		return textEvent("thought", u.AgentThoughtChunk.Content), nil
	case u.ToolCall != nil:
		return c.toolCall(at, u.ToolCall), nil
	case u.ToolCallUpdate != nil:
		return c.toolUpdate(at, u.ToolCallUpdate), nil
	case u.ConfigOptionUpdate != nil:
		c.configuration.Mu.Lock()
		c.configuration.Options = append([]acp.SessionConfigOption(nil), u.ConfigOptionUpdate.ConfigOptions...)
		c.configuration.Mu.Unlock()
		return agentbotv1.Event{Kind: "configuration"}, nil
	case u.CurrentModeUpdate != nil:
		c.configuration.Mu.Lock()
		if c.configuration.Modes == nil {
			c.configuration.Mu.Unlock()
			return agentbotv1.Event{}, nil
		}
		c.configuration.Modes.CurrentModeId = u.CurrentModeUpdate.CurrentModeId
		c.configuration.Mu.Unlock()
		return agentbotv1.Event{Kind: "configuration"}, nil
	case u.Plan != nil:
		return planEvent(u.Plan)
	default:
		return agentbotv1.Event{}, nil
	}
}

func textEvent(kind string, content acp.ContentBlock) agentbotv1.Event {
	ev := agentbotv1.Event{Kind: kind}
	if content.Text != nil {
		ev.Text = content.Text.Text
	}
	return ev
}
func usageEvent(u *acp.SessionUsageUpdate) agentbotv1.Event {
	if u.Used < 0 || u.Size < 0 {
		return agentbotv1.Event{}
	}
	ev := agentbotv1.Event{Kind: "usage", ContextUsage: agentbotv1.ContextUsageFromMeta(u.Used, u.Size, u.Meta, time.Now())}
	if usage := nativeDetailedUsage(u.Meta); usage != nil && usage.SchemaVersion == 1 && validNativeDetailedUsage(usage) {
		ev.InputTokens, ev.OutputTokens = usage.InputTokens, usage.OutputTokens
		ev.ReasoningTokens, ev.CacheReadTokens, ev.CacheWriteTokens = usage.ReasoningTokens, usage.CacheReadTokens, usage.CacheWriteTokens
		ev.UsageScope, ev.ReasoningIncludedInOutput = usage.Scope, usage.ReasoningIncludedInOutput
		if cost := u.Cost; validReportedCost(cost) {
			amount := cost.Amount
			ev.ReportedCostUSD = &amount
		}
	}
	return ev
}
func validReportedCost(cost *acp.Cost) bool {
	return cost != nil && strings.EqualFold(cost.Currency, "USD") && cost.Amount >= 0 && !math.IsNaN(cost.Amount) && !math.IsInf(cost.Amount, 0)
}
func (c *Client) toolCall(at *turnState, u *acp.SessionUpdateToolCall) agentbotv1.Event {
	ev := agentbotv1.Event{Kind: "tool", ToolID: string(u.ToolCallId), Title: u.Title, Status: string(u.Status)}
	var truncation toolTruncation
	ev.Data, truncation = mergeToolData(nil, truncation, u.Kind, u.Content, u.Locations, u.RawInput, u.RawOutput, at.secrets)
	ev.MCP = at.mcpToolIdentity(c.runtimeID, ev.ToolID, u.Meta, u.RawInput)
	if ev.MCP != nil {
		ev.Status = harness.ObservedMCPStatus(c.runtimeID, ev.Status, u.RawOutput)
	}
	at.mu.Lock()
	at.tools[ev.ToolID] = toolSnapshot{Title: ev.Title, Status: ev.Status, Data: ev.Data, Truncation: truncation, MCP: ev.MCP}
	at.mu.Unlock()
	return ev
}
func (c *Client) toolUpdate(at *turnState, u *acp.SessionToolCallUpdate) agentbotv1.Event {
	ev := agentbotv1.Event{Kind: "tool", ToolID: string(u.ToolCallId)}
	at.mu.Lock()
	snapshot := at.tools[ev.ToolID]
	at.mu.Unlock()
	ev.Title, ev.Status, ev.Data = snapshot.Title, snapshot.Status, snapshot.Data
	truncation := snapshot.Truncation
	ev.MCP = at.mcpToolIdentity(c.runtimeID, ev.ToolID, u.Meta, u.RawInput)
	if u.Title != nil {
		ev.Title = *u.Title
	}
	if u.Status != nil {
		ev.Status = string(*u.Status)
	}
	if ev.MCP != nil {
		ev.Status = harness.ObservedMCPStatus(c.runtimeID, ev.Status, u.RawOutput)
	}
	if toolUpdateHasData(u) {
		kind := acp.ToolKind("")
		if u.Kind != nil {
			kind = *u.Kind
		}
		ev.Data, truncation = mergeToolData(snapshot.Data, truncation, kind, u.Content, u.Locations, u.RawInput, u.RawOutput, at.secrets)
	}
	at.mu.Lock()
	at.tools[ev.ToolID] = toolSnapshot{Title: ev.Title, Status: ev.Status, Data: ev.Data, Truncation: truncation, MCP: ev.MCP}
	at.mu.Unlock()
	return ev
}
func toolUpdateHasData(u *acp.SessionToolCallUpdate) bool {
	return u.Kind != nil || u.Content != nil || u.Locations != nil || u.RawInput != nil || u.RawOutput != nil
}
func planEvent(plan *acp.SessionUpdatePlan) (agentbotv1.Event, error) {
	type planEntry struct {
		Content  string `json:"content"`
		Priority string `json:"priority"`
		Status   string `json:"status"`
	}
	entries := make([]planEntry, 0, len(plan.Entries))
	for _, entry := range plan.Entries {
		if entry.Status != acp.PlanEntryStatusPending && entry.Status != acp.PlanEntryStatusInProgress && entry.Status != acp.PlanEntryStatusCompleted {
			return agentbotv1.Event{}, errors.New("invalid ACP plan entry status")
		}
		entries = append(entries, planEntry{Content: entry.Content, Priority: string(entry.Priority), Status: string(entry.Status)})
	}
	data, _ := json.Marshal(struct {
		Entries []planEntry `json:"entries"`
	}{Entries: entries})
	return agentbotv1.Event{Kind: "plan", Data: data}, nil
}

type nativeUsageMetadata struct {
	SchemaVersion                                                                 int    `json:"schemaVersion"`
	Scope                                                                         string `json:"scope"`
	InputTokens, OutputTokens, ReasoningTokens, CacheReadTokens, CacheWriteTokens int    `json:"-"`
	ReasoningIncludedInOutput                                                     bool   `json:"reasoningIncludedInOutput"`
}

func (usage *nativeUsageMetadata) UnmarshalJSON(data []byte) error {
	type wire struct {
		SchemaVersion             int    `json:"schemaVersion"`
		Scope                     string `json:"scope"`
		InputTokens               int    `json:"inputTokens"`
		OutputTokens              int    `json:"outputTokens"`
		ReasoningTokens           int    `json:"reasoningTokens"`
		CacheReadTokens           int    `json:"cacheReadTokens"`
		CacheWriteTokens          int    `json:"cacheWriteTokens"`
		ReasoningIncludedInOutput bool   `json:"reasoningIncludedInOutput"`
	}
	var value wire
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*usage = nativeUsageMetadata(value)
	return nil
}

func nativeDetailedUsage(meta map[string]any) *nativeUsageMetadata {
	value, ok := meta["fusion/usage"]
	if !ok {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var usage nativeUsageMetadata
	if json.Unmarshal(encoded, &usage) != nil {
		return nil
	}
	return &usage
}

func validNativeDetailedUsage(usage *nativeUsageMetadata) bool {
	if usage == nil {
		return false
	}
	for _, value := range []int{usage.InputTokens, usage.OutputTokens, usage.ReasoningTokens, usage.CacheReadTokens, usage.CacheWriteTokens} {
		if value < 0 {
			return false
		}
	}
	return usage.Scope == "model_call" || usage.Scope == "turn" || usage.Scope == ""
}
