package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type memberMCPAccess struct {
	denied bool
	calls  int
}

func (a *memberMCPAccess) AuthorizeMemberMCPUsage(_ context.Context, _ iam.Principal, workspace, id, version string) (string, error) {
	a.calls++
	if a.denied || workspace != "ws" || id != "weather" || (version != "1" && version != "2") {
		return "", workspaceagent.ErrForbidden
	}
	return "get-weather", nil
}

func appendMemberUsage(t *testing.T, detail *workspaceagent.ConversationDetail, version, call, status string) {
	t.Helper()
	record := native.RuntimeUsageEvent{SchemaVersion: 1, EventID: strconv.Itoa(len(detail.Events)), Kind: native.RuntimeUsageMemberMCP, ID: "weather", Name: "asset-internal-routing-name", Version: version, CallID: call, Status: status}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	detail.Events = append(detail.Events, workspaceagent.Event{Cursor: uint64(len(detail.Events) + 1), TurnID: "turn-a", Type: workspaceagent.EventRuntimeUsage, Data: data})
}

func TestMemberMCPUsageProjectsActualCallsVersionsAndCurrentAccess(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{WorkspaceID: "ws"}, Turns: []workspaceagent.Turn{{ID: "turn-a", Status: workspaceagent.TurnRunning}}}
	access := &memberMCPAccess{}
	app := &workspaceagent.Application{}
	if err := app.SetMemberMCPUsageAuthorizer(access); err != nil {
		t.Fatal(err)
	}
	appendMemberUsage(t, &detail, "1", "pending", "pending")
	appendMemberUsage(t, &detail, "1", "one", "in_progress")
	appendMemberUsage(t, &detail, "1", "one", "completed")
	appendMemberUsage(t, &detail, "1", "one", "completed")
	appendMemberUsage(t, &detail, "2", "two", "in_progress")
	appendMemberUsage(t, &detail, "2", "three", "failed")
	appendMemberUsage(t, &detail, "2", "four", "cancelled")
	usage, err := app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 2 || access.calls != 2 {
		t.Fatalf("usage=%+v calls=%d err=%v", usage, access.calls, err)
	}
	if usage.MCP[0].Name != "get-weather" || usage.MCP[0].CallCount != 1 || usage.MCP[0].ActiveCalls != 0 || usage.MCP[0].ReleaseVersion != "1" {
		t.Fatalf("historical version or replay changed: %+v", usage.MCP[0])
	}
	if usage.MCP[1].CallCount != 3 || usage.MCP[1].ActiveCalls != 1 || usage.MCP[1].FailedCalls != 1 || usage.MCP[1].CancelledCalls != 1 {
		t.Fatalf("call outcome lost: %+v", usage.MCP[1])
	}
	access.denied = true
	usage, err = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 0 {
		t.Fatalf("revoked MCP still visible: %+v %v", usage, err)
	}
}

func TestMemberMCPUsageRejectsRawUnboundFramesAndUnknownTurns(t *testing.T) {
	detail, identity := nativeMCPUsageFixture(t)
	detail.Turns[0].MCPSelection = nil
	appendNativeMCPUsage(t, &detail, native.Event{Kind: "tool", ToolID: "forged", Status: "completed", MCP: identity})
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{MemberMCPAccess: &memberMCPAccess{}})
	usage, err := app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 0 {
		t.Fatalf("raw member frame gained authority: %+v %v", usage, err)
	}
	appendMemberUsage(t, &detail, "1", "one", "completed")
	detail.Events[len(detail.Events)-1].TurnID = "foreign-turn"
	usage, _ = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if len(usage.MCP) != 0 {
		t.Fatal("unknown turn gained usage")
	}
	detail.Events[len(detail.Events)-1].TurnID = "turn-a"
	(*app.MemberMCPAccessPtrForTest()) = nil
	usage, _ = app.RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if len(usage.MCP) != 0 || !errors.Is(app.SetMemberMCPUsageAuthorizer(nil), workspaceagent.ErrInvalid) {
		t.Fatal("missing current authorizer accepted")
	}
}
