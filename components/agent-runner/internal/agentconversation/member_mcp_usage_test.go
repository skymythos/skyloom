package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestMemberMCPUsageRequiresFrozenIdentityAndMemberWriter(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"called", "pending", "unknown-server", "wrong-version", "wrong-asset", "generic-writer", "no-lock"} {
		t.Run(scenario, func(t *testing.T) {
			s := openTest(t)
			turn := prepareTelemetryMember(t, s)
			binding := native.MCPToolIdentity{ID: "weather", Name: "天气查询", ReleaseVersion: "1.0.0", Server: "get-weather"}
			claimed := binding
			claimed.Name = "untrusted-name"
			frame := native.Event{Sequence: 1, Kind: "tool", ToolID: "call", Status: "in_progress", MCP: &claimed, Text: "private-output"}
			locks := []native.MCPToolIdentity{binding}
			switch scenario {
			case "pending":
				frame.Status = "pending"
			case "unknown-server":
				claimed.Server = "foreign"
			case "wrong-version":
				claimed.ReleaseVersion = "2.0.0"
			case "wrong-asset":
				claimed.ID = "foreign"
			case "no-lock":
				locks = nil
			}
			for range 2 {
				var err error
				if scenario == "generic-writer" {
					err = s.AppendNative(t.Context(), "workspace", "member-telemetry", turn, frame)
				} else {
					err = s.AppendMemberMCPProgress(t.Context(), "workspace", "member-telemetry", turn, "member-one", frame, locks)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			assertMemberMCPUsageCount(t, s, scenario == "called")
			if err := s.AppendMemberMCPProgress(t.Context(), "workspace", "member-telemetry", turn, "foreign-member", frame, locks); !errors.Is(err, ErrForbidden) {
				t.Fatalf("foreign member: %v", err)
			}
		})
	}
}

func assertMemberMCPUsageCount(t *testing.T, s *Store, called bool) {
	t.Helper()
	detail, err := s.Detail(t.Context(), "workspace", "member-telemetry")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range detail.Events {
		if event.Type != native.RuntimeUsageEventType {
			continue
		}
		count++
		var record native.RuntimeUsageEvent
		if json.Unmarshal(event.Data, &record) != nil || record.Name != "天气查询" || record.ID != "weather" || record.Version != "1.0.0" || record.CallID != "call" || record.Kind != native.RuntimeUsageMemberMCP {
			t.Fatalf("untrusted or incomplete usage fact: %s", event.Data)
		}
	}
	if (count == 1) != called || count > 1 {
		t.Fatalf("usage facts=%d called=%v", count, called)
	}
}

func TestMemberMCPUsageAndNativeFrameCommitAtomically(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	turn := prepareTelemetryMember(t, s)
	identity := native.MCPToolIdentity{ID: "weather", Name: "天气查询", ReleaseVersion: "1.0.0", Server: "get-weather"}
	frame := native.Event{Sequence: 1, Kind: "tool", ToolID: "call", Status: "completed", MCP: &identity}
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER fail_member_usage BEFORE INSERT ON events WHEN json_extract(NEW.document,'$.type')='runtime.usage' BEGIN SELECT RAISE(ABORT,'usage unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	appendProgress := func() error {
		return s.AppendMemberMCPProgress(t.Context(), "workspace", "member-telemetry", turn, "member-one", frame, []native.MCPToolIdentity{identity})
	}
	if err := appendProgress(); err == nil {
		t.Fatal("usage write failure was hidden")
	}
	detail, err := s.Detail(t.Context(), "workspace", "member-telemetry")
	if err != nil || len(detail.Events) != 1 {
		t.Fatalf("partial native frame committed: %+v %v", detail.Events, err)
	}
	if _, err = s.db.ExecContext(t.Context(), `DROP TRIGGER fail_member_usage`); err != nil {
		t.Fatal(err)
	}
	if err = appendProgress(); err != nil {
		t.Fatal(err)
	}
	assertMemberMCPUsageCount(t, s, true)
	for _, kind := range []string{"completed", "failed"} {
		frame.Kind = kind
		if err = appendProgress(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("member native terminal accepted: %v", err)
		}
	}
	forged := native.RuntimeUsageEvent{SchemaVersion: 1, EventID: "forged", Kind: native.RuntimeUsageMemberMCP, ID: "weather", Name: "天气查询", Version: "1.0.0", CallID: "fake", Status: "completed"}
	if err = s.AppendPlatformEvent(t.Context(), "workspace", "member-telemetry", turn, api.Event{Type: native.RuntimeUsageEventType, Data: encode(forged)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("generic platform writer forged member usage: %v", err)
	}
}
