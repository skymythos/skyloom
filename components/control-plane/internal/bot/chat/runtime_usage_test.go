package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type runtimeSkillResolver struct{ available bool }

func (r *runtimeSkillResolver) ResolveInstructions(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	if !r.available {
		return nil, nil
	}
	return []workspaceagent.InstructionSource{{Kind: "system_skill", ID: "skill-a", Name: "Review", Version: "v2", Enabled: true}}, nil
}

type runtimeReleaseResolver struct{ available bool }

func (r *runtimeReleaseResolver) ResolveChatSkills(_ context.Context, _ iam.Principal, _ string, refs []workspaceagent.SkillReference) ([]workspaceagent.SkillReference, error) {
	if !r.available {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	return refs, nil
}

func TestRuntimeUsageProjectionDeduplicatesAndRespectsCurrentSkillAccess(t *testing.T) {
	resolver := &runtimeSkillResolver{available: true}
	releases := &runtimeReleaseResolver{available: true}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Instructions: resolver, Skills: releases})
	events := []workspaceagent.Event{}
	for index, record := range []agentbotv1.RuntimeUsageEvent{
		{SchemaVersion: 1, EventID: "read-1", Kind: agentbotv1.RuntimeUsageSkillRead, ID: "skill-a", Name: "Review", Version: "v1"},
		{SchemaVersion: 1, EventID: "start-1", Kind: agentbotv1.RuntimeUsageMCPStart, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: "call-1"},
		{SchemaVersion: 1, EventID: "start-1", Kind: agentbotv1.RuntimeUsageMCPStart, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: "call-1"},
		{SchemaVersion: 1, EventID: "end-1", Kind: agentbotv1.RuntimeUsageMCPEnd, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: "call-1"},
	} {
		data, _ := json.Marshal(record)
		events = append(events, workspaceagent.Event{Cursor: uint64(index + 1), TurnID: "turn-a", Type: workspaceagent.EventRuntimeUsage, Data: data})
	}
	detail := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "turn-a", Status: workspaceagent.TurnRunning}}, Events: events}
	usage, err := app.RuntimeUsageForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, detail)
	if err != nil || len(usage.Skills) != 1 || usage.Skills[0].LastUsedTurnID != "turn-a" || usage.Skills[0].ReleaseVersion != "v1" || len(usage.MCP) != 1 || usage.MCP[0].CallCount != 1 || usage.MCP[0].ActiveCalls != 0 {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
	releases.available = false
	usage, err = app.RuntimeUsageForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, detail)
	if err != nil || len(usage.Skills) != 0 {
		t.Fatalf("unreadable historical release = %+v, err = %v", usage, err)
	}
	releases.available = true
	resolver.available = false
	usage, err = app.RuntimeUsageForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, detail)
	if err != nil || len(usage.Skills) != 0 || len(usage.MCP) != 1 {
		t.Fatalf("revoked usage = %+v, err = %v", usage, err)
	}
}

func TestObservedPlatformToolPersistsStartBeforeExecution(t *testing.T) {
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: "query", Version: "v1", Description: "query", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}
	sequence := []string{}
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		sequence = append(sequence, "execute")
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	appendEvent := func(_ context.Context, event workspaceagent.Event) error {
		var record agentbotv1.RuntimeUsageEvent
		if json.Unmarshal(event.Data, &record) != nil {
			t.Fatal("invalid event")
		}
		sequence = append(sequence, record.Kind)
		return nil
	}
	_, err = workspaceagent.ObserveRuntimeTool(t.Context(), tools[0], agentruntime.RuntimeToolCall{Name: "query__v1", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)}, nil, appendEvent)
	if err != nil || len(sequence) != 3 || sequence[0] != agentbotv1.RuntimeUsageMCPStart || sequence[1] != "execute" || sequence[2] != agentbotv1.RuntimeUsageMCPEnd {
		t.Fatalf("sequence = %v, err = %v", sequence, err)
	}
	sequence = nil
	_, err = workspaceagent.ObserveRuntimeTool(t.Context(), tools[0], agentruntime.RuntimeToolCall{Name: "query__v1", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)}, nil, func(context.Context, workspaceagent.Event) error { return errors.New("store failed") })
	if err == nil || len(sequence) != 0 {
		t.Fatalf("failed persistence executed tool: sequence = %v, err = %v", sequence, err)
	}
}
