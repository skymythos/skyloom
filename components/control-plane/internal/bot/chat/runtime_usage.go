package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const EventRuntimeUsage EventType = agentbotv1.RuntimeUsageEventType

func runtimeUsageEvent(kind, id, name, version, callID string) (Event, error) {
	eventID, err := newID("usage-")
	if err != nil {
		return Event{}, err
	}
	data, err := json.Marshal(agentbotv1.RuntimeUsageEvent{SchemaVersion: 1, EventID: eventID, Kind: kind, ID: id, Name: name, Version: version, CallID: callID})
	return Event{Type: EventRuntimeUsage, Data: data}, err
}

// observeRuntimeTool surrounds the already-authorized executor. The start
// event must be durable before a platform call begins. An end-write failure
// cannot replay a tool with possible side effects; terminal Turns also close
// any active count in the read projection.
func observeRuntimeTool(ctx context.Context, tool agentruntime.RuntimeTool, call agentruntime.RuntimeToolCall, instructions *InstructionSnapshot, appendEvent func(context.Context, Event) error) (json.RawMessage, error) {
	if appendEvent == nil || call.Name == NativeAskUserTool {
		return tool.Execute(ctx, call)
	}
	if call.Name == "system_skill_read__v1" {
		out, err := tool.Execute(ctx, call)
		if err != nil {
			return out, err
		}
		var input struct {
			SkillID string `json:"skillId"`
			Path    string `json:"path"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil || input.Path == "" || instructions == nil {
			return out, nil
		}
		for _, source := range instructions.Sources {
			if isFrozenSkillSource(source) && source.Enabled && source.ID == input.SkillID {
				event, e := runtimeUsageEvent(agentbotv1.RuntimeUsageSkillRead, source.ID, source.Name, source.Version, "")
				if e != nil {
					return nil, e
				}
				if e = appendEvent(ctx, event); e != nil {
					return nil, e
				}
				break
			}
		}
		return out, nil
	}
	callID, err := newID("mcp-call-")
	if err != nil {
		return nil, err
	}
	start, err := runtimeUsageEvent(agentbotv1.RuntimeUsageMCPStart, "skymythos-platform", "SkyMythos Platform", "", callID)
	if err != nil {
		return nil, err
	}
	if err = appendEvent(ctx, start); err != nil {
		return nil, err
	}
	out, executeErr := tool.Execute(ctx, call)
	if executeErr != nil {
		if authErr, ok := errors.AsType[ConnectorAuthorizationError](executeErr); ok {
			recordConnectorAuthorizationEvent(ctx, call.WorkspaceID, authErr.ConnectorAuthorization(), appendEvent)
		}
	}
	end, err := runtimeMCPFinishEvent(callID, executeErr)
	if err == nil {
		_ = appendEvent(ctx, end)
	}
	return out, executeErr
}

// runtimeUsage projects only execution-boundary events. A frozen instruction
// or advertised capability alone does not prove that it was used.
func (a *Application) runtimeUsage(ctx context.Context, principal identity.Principal, detail ConversationDetail) (*agentbotv1.RuntimeUsage, error) {
	usage := &agentbotv1.RuntimeUsage{Skills: []agentbotv1.RuntimeSkillUsage{}, MCP: []agentbotv1.RuntimeMCPUsage{}, Processes: []agentbotv1.RuntimeProcessUsage{}}
	if len(detail.Events) == 0 {
		return usage, nil
	}
	allowedSkills, err := a.runtimeUsageSkillSources(ctx, principal, detail)
	if err != nil {
		return nil, err
	}
	events := append([]Event(nil), detail.Events...)
	sort.SliceStable(events, func(i, j int) bool { return events[i].Cursor < events[j].Cursor })
	seenEvents, releaseAccess := map[string]struct{}{}, map[string]bool{}
	memberMCPAccess := map[string]string{}
	skills := map[string]agentbotv1.RuntimeSkillUsage{}
	mcp := newRuntimeMCPProjection(detail.Turns)
	for _, event := range events {
		if event.TurnID == "" {
			continue
		}
		if event.Type == EventAgentACP {
			mcp.observeNative(event, detail.Turns)
			continue
		}
		if event.Type != EventRuntimeUsage {
			continue
		}
		var record agentbotv1.RuntimeUsageEvent
		if json.Unmarshal(event.Data, &record) != nil || record.SchemaVersion != 1 || record.EventID == "" {
			continue
		}
		if _, duplicate := seenEvents[record.EventID]; duplicate {
			continue
		}
		seenEvents[record.EventID] = struct{}{}
		if record.Kind == agentbotv1.RuntimeUsageSkillRead {
			a.projectRuntimeSkill(ctx, principal, detail, event, record, allowedSkills, releaseAccess, skills)
		} else if record.Kind == agentbotv1.RuntimeUsageMemberMCP {
			a.projectMemberMCP(ctx, principal, detail, event, record, memberMCPAccess, mcp)
		} else {
			mcp.observePlatform(event.TurnID, record)
		}
	}
	for _, skill := range skills {
		usage.Skills = append(usage.Skills, skill)
	}
	usage.MCP = mcp.result()
	sort.Slice(usage.Skills, func(i, j int) bool { return strings.Compare(usage.Skills[i].ID, usage.Skills[j].ID) < 0 })
	return usage, nil
}
