package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type runtimeMCPCall struct {
	item, turn, status string
}

type runtimeMCPProjection struct {
	items map[string]*native.RuntimeMCPUsage
	calls map[string]runtimeMCPCall
	turns map[string]TurnStatus
}

func newRuntimeMCPProjection(turns []Turn) *runtimeMCPProjection {
	result := &runtimeMCPProjection{items: map[string]*native.RuntimeMCPUsage{}, calls: map[string]runtimeMCPCall{}, turns: map[string]TurnStatus{}}
	for _, turn := range turns {
		result.turns[turn.ID] = turn.Status
	}
	return result
}

func runtimeMCPFinishEvent(callID string, executeErr error) (Event, error) {
	status := "succeeded"
	if executeErr != nil {
		status = "failed"
		if errors.Is(executeErr, context.Canceled) {
			status = "canceled"
		}
	}
	id, err := newID("usage-")
	if err != nil {
		return Event{}, err
	}
	data, err := json.Marshal(native.RuntimeUsageEvent{SchemaVersion: 1, EventID: id, Kind: native.RuntimeUsageMCPEnd, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: callID, Status: status})
	return Event{Type: EventRuntimeUsage, Data: data}, err
}

func (p *runtimeMCPProjection) observePlatform(turn string, event native.RuntimeUsageEvent) {
	if event.ID != "skymythos-platform" || event.CallID == "" {
		return
	}
	key := turn + ":platform:" + event.CallID
	switch event.Kind {
	case native.RuntimeUsageMCPStart:
		p.observe(key, turn, event.ID, "SkyMythos Platform", "", "running")
	case native.RuntimeUsageMCPEnd:
		if _, exists := p.calls[key]; exists && validRuntimeMCPStatus(event.Status) {
			p.observe(key, turn, event.ID, "SkyMythos Platform", "", event.Status)
		}
	}
}

func (p *runtimeMCPProjection) observeNative(event Event, turns []Turn) {
	var frame native.Event
	if json.Unmarshal(event.Data, &frame) != nil {
		return
	}
	if frame.Kind == "failed" && frame.ErrorCode == "cancelled" && frame.Status == "cancelled" {
		p.cancelNativeCalls(event.TurnID)
		return
	}
	if frame.Kind != "tool" || frame.MCP == nil || frame.ToolID == "" || !selectedMCPIdentity(turns, event.TurnID, frame.MCP) {
		return
	}
	status := nativeMCPStatus(frame.Status)
	if status == "" {
		return
	}
	identity := frame.MCP
	p.observe(event.TurnID+":native:"+frame.ToolID, event.TurnID, identity.ID, identity.Name, identity.ReleaseVersion, status)
}

func selectedMCPIdentity(turns []Turn, id string, identity *native.MCPToolIdentity) bool {
	for _, turn := range turns {
		if turn.ID != id {
			continue
		}
		if hasSelectedTurnMCP(turn, identity) || hasInstalledTurnMCP(turn.Instructions, identity) {
			return true
		}
	}
	return false
}

func hasSelectedTurnMCP(turn Turn, identity *native.MCPToolIdentity) bool {
	if turn.MCPSelection == nil {
		return false
	}
	for _, binding := range turn.MCPSelection.Artifacts {
		if binding.Kind == "mcp" && binding.ID == identity.ID && binding.Version == identity.ReleaseVersion {
			return true
		}
	}
	return false
}

func hasInstalledTurnMCP(instructions *InstructionSnapshot, identity *native.MCPToolIdentity) bool {
	if instructions == nil {
		return false
	}
	for _, source := range instructions.Sources {
		if source.Enabled && source.Kind == "installed_mcp" && source.ID == identity.ID && source.Version == identity.ReleaseVersion {
			return true
		}
	}
	return false
}

func nativeMCPStatus(status string) string {
	switch status {
	case "in_progress":
		return "running"
	case "completed":
		return "succeeded"
	case "failed":
		return "failed"
	case "canceled", "cancelled":
		return "canceled"
	default:
		return ""
	}
}

func validRuntimeMCPStatus(status string) bool {
	return status == "" || status == "running" || status == "succeeded" || status == "failed" || status == "canceled"
}

func (p *runtimeMCPProjection) observe(key, turn, id, name, version, status string) {
	itemKey := id + "\x00" + version
	previous, exists := p.calls[key]
	if exists && (previous.item != itemKey || previous.status != "running" || previous.status == status) {
		return
	}
	item := p.items[itemKey]
	if item == nil {
		item = &native.RuntimeMCPUsage{ID: id, Name: name, ReleaseVersion: version}
		p.items[itemKey] = item
	}
	if !exists {
		item.CallCount++
	}
	switch status {
	case "failed":
		item.FailedCalls++
	case "canceled":
		item.CancelledCalls++
	}
	item.LastStatus = status
	p.calls[key] = runtimeMCPCall{item: itemKey, turn: turn, status: status}
}

func (p *runtimeMCPProjection) cancelNativeCalls(turn string) {
	for key, call := range p.calls {
		if call.turn == turn && call.status == "running" && strings.HasPrefix(key, turn+":native:") {
			item := p.items[call.item]
			p.observe(key, turn, item.ID, item.Name, item.ReleaseVersion, "canceled")
		}
	}
}

func (p *runtimeMCPProjection) result() []native.RuntimeMCPUsage {
	result := make([]native.RuntimeMCPUsage, 0, len(p.items))
	for _, item := range p.items {
		item.ActiveCalls = 0
	}
	for _, call := range p.calls {
		if call.status == "running" && p.turns[call.turn] == TurnRunning {
			p.items[call.item].ActiveCalls++
		}
	}
	for _, item := range p.items {
		if item.LastStatus == "running" && item.ActiveCalls == 0 {
			item.LastStatus = ""
		}
		result = append(result, *item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ID == result[j].ID {
			return result[i].ReleaseVersion < result[j].ReleaseVersion
		}
		return result[i].ID < result[j].ID
	})
	return result
}
