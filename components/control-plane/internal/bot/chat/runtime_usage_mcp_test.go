package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func nativeMCPUsageFixture(t *testing.T) (workspaceagent.ConversationDetail, *native.MCPToolIdentity) {
	t.Helper()
	turn := workspaceagent.Turn{ID: "turn-a", Status: workspaceagent.TurnRunning, MCPSelection: &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "search", Version: "3", TemplateVersion: "3"}}}}
	return workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{turn}}, &native.MCPToolIdentity{ID: "search", Name: "Search", ReleaseVersion: "3", Server: "selected-one", Tool: "lookup"}
}

func appendNativeMCPUsage(t *testing.T, detail *workspaceagent.ConversationDetail, frame native.Event) {
	t.Helper()
	data, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	detail.Events = append(detail.Events, workspaceagent.Event{Cursor: uint64(len(detail.Events) + 1), TurnID: "turn-a", Type: workspaceagent.EventAgentACP, Data: data})
}

func TestNativeMCPUsageRequiresExecutionEvidenceAndDeduplicatesTerminal(t *testing.T) {
	detail, identity := nativeMCPUsageFixture(t)
	app := &workspaceagent.Application{}
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "pending", MCP: identity})
	usage, err := app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 0 {
		t.Fatalf("advertised tool counted as called: %+v %v", usage, err)
	}
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "in_progress", MCP: identity})
	usage, err = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 1 || usage.MCP[0].CallCount != 1 || usage.MCP[0].ActiveCalls != 1 || usage.MCP[0].LastStatus != "running" {
		t.Fatalf("active invocation lost: %+v %v", usage, err)
	}
	for range 2 {
		appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "failed", MCP: identity})
	}
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "completed", MCP: identity})
	usage, err = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 1 || usage.MCP[0].FailedCalls != 1 || usage.MCP[0].CallCount != 1 || usage.MCP[0].ActiveCalls != 0 || usage.MCP[0].LastStatus != "failed" || usage.MCP[0].ReleaseVersion != "3" {
		t.Fatalf("terminal replay changed usage: %+v %v", usage, err)
	}
}

func TestNativeMCPUsageRejectsUnselectedSourcesAndMetadataRetargeting(t *testing.T) {
	detail, identity := nativeMCPUsageFixture(t)
	for _, change := range []func(*native.MCPToolIdentity){func(value *native.MCPToolIdentity) { value.ID = "foreign" }, func(value *native.MCPToolIdentity) { value.ReleaseVersion = "4" }} {
		value := *identity
		change(&value)
		appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "foreign", Status: "completed", MCP: &value})
	}
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "message", ToolID: "fake", Status: "completed", MCP: identity})
	detail.Events = append(detail.Events, workspaceagent.Event{Type: workspaceagent.EventAgentACP, TurnID: "turn-a", Data: json.RawMessage(`{`)})
	usage, err := (&workspaceagent.Application{}).RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 0 {
		t.Fatalf("unselected MCP acquired usage: %+v %v", usage, err)
	}
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "in_progress", MCP: identity})
	foreign := *identity
	foreign.ReleaseVersion = "4"
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "completed", MCP: &foreign})
	usage, _ = (&workspaceagent.Application{}).RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if usage.MCP[0].ActiveCalls != 1 || usage.MCP[0].LastStatus != "running" {
		t.Fatal("unselected version ended an authorized invocation")
	}
}

func TestNativeMCPUsageDistinguishesUnknownExitFromConfirmedCancellation(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		detail, identity := nativeMCPUsageFixture(t)
		appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "call", Status: "in_progress", MCP: identity})
		detail.Turns[0].Status = workspaceagent.TurnCanceled
		if confirmed {
			appendNativeMCPUsage(t, &detail, native.Event{Kind: "failed", ErrorCode: "cancelled", Status: "cancelled"})
			appendNativeMCPUsage(t, &detail, native.Event{Kind: "failed", ErrorCode: "cancelled", Status: "cancelled"})
		} else {
			appendNativeMCPUsage(t, &detail, native.Event{Kind: "failed", ErrorCode: "cancelled"})
		}
		usage, err := (&workspaceagent.Application{}).RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
		if err != nil || len(usage.MCP) != 1 || usage.MCP[0].ActiveCalls != 0 {
			t.Fatalf("terminal turn retained live count: %+v %v", usage, err)
		}
		want := ""
		if confirmed {
			want = "canceled"
		}
		if usage.MCP[0].LastStatus != want || (usage.MCP[0].CancelledCalls == 1) != confirmed {
			t.Fatalf("invented or lost cancellation: %+v", usage.MCP[0])
		}
	}
}

func TestRuntimeMCPProjectionKeepsVersionsAndIgnoresOrphanEnd(t *testing.T) {
	projection := workspaceagent.NewRuntimeMCPProjection([]workspaceagent.Turn{{ID: "t", Status: workspaceagent.TurnRunning}})
	projection.ObservePlatformForTest("t", native.RuntimeUsageEvent{ID: "skymythos-platform", CallID: "orphan", Kind: native.RuntimeUsageMCPEnd, Status: "failed"})
	for _, status := range []string{"completed", "failed", "canceled", "cancelled", "in_progress", "pending"} {
		got := workspaceagent.NativeMCPStatus(status)
		if status != "pending" && got == "" {
			t.Fatalf("missing native status %s", status)
		}
	}
	projection.ObserveForTest("t:native:one", "t", "asset", "Asset", "1", "succeeded")
	projection.ObserveForTest("t:native:two", "t", "asset", "Asset", "2", "running")
	projection.ObserveForTest("t:native:two", "t", "asset", "Asset", "1", "failed")
	for range 2 {
		got := projection.ResultForTest()
		if len(got) != 2 || got[0].ReleaseVersion != "1" || got[1].ReleaseVersion != "2" || got[1].ActiveCalls != 1 || got[1].FailedCalls != 0 {
			t.Fatalf("version identity or idempotent projection lost: %+v", got)
		}
	}
	if workspaceagent.ValidRuntimeMCPStatus("invented") {
		t.Fatal("invalid MCP status accepted")
	}
}

func TestRuntimeSelectedSkillUsageRequiresFrozenReadAndCurrentAccess(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{WorkspaceID: "ws"}, Turns: []workspaceagent.Turn{{ID: "turn-a", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "selected_skill", ID: "skill-a", Name: "Review", Version: "2", Enabled: true}}}}}}
	data, _ := json.Marshal(native.RuntimeUsageEvent{SchemaVersion: 1, EventID: "read", Kind: native.RuntimeUsageSkillRead, ID: "skill-a", Version: "2"})
	detail.Events = []workspaceagent.Event{{Type: workspaceagent.EventRuntimeUsage, TurnID: "turn-a", Data: data}}
	releases := &runtimeReleaseResolver{available: true}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Skills: releases})
	usage, err := app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.Skills) != 1 || usage.Skills[0].ReleaseVersion != "2" || usage.Skills[0].Name != "Review" {
		t.Fatalf("selected skill read lost: %+v %v", usage, err)
	}
	releases.available = false
	usage, _ = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if len(usage.Skills) != 0 {
		t.Fatal("revoked selected skill still reported")
	}
	releases.available = true
	detail.Events[0].TurnID = "other-turn"
	usage, _ = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if len(usage.Skills) != 0 {
		t.Fatal("selected skill read escaped frozen turn scope")
	}
	(*app.SkillsPtrForTest()) = nil
	detail.Events[0].TurnID = "turn-a"
	usage, _ = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if len(usage.Skills) != 0 {
		t.Fatal("selected skill reported without current authorization")
	}
}

func TestRuntimeMCPFinishEventPreservesFailureClassWithoutErrorText(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status string
	}{{nil, "succeeded"}, {errors.New("private-token"), "failed"}, {context.Canceled, "canceled"}} {
		event, err := workspaceagent.RuntimeMCPFinishEvent("call", tc.err)
		var record native.RuntimeUsageEvent
		if err != nil || json.Unmarshal(event.Data, &record) != nil || record.Status != tc.status || record.CallID != "call" {
			t.Fatalf("finish=%+v record=%+v err=%v", event, record, err)
		}
	}
}
