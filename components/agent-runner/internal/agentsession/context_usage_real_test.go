package agentsession

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

// 真实模型先由 deploy/tests/context-usage-real.mjs 驱动，再将其脱敏 ACP
// 用量流送过 Runner 的实际接收边界。默认跳过，不能以替身冒充真实模型。
func TestRealContextUsageProjection(t *testing.T) {
	path := os.Getenv("FUSION_REAL_CONTEXT_EVIDENCE")
	if path == "" {
		t.Skip("需要真实会话用量证据")
	}
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		Updates []struct {
			Used, Size int
			Details    map[string]any
		}
	}
	if err := json.Unmarshal(encoded, &evidence); err != nil {
		t.Fatal(err)
	}
	var events []agentbotv1.Event
	c := &client{runtime: &runtime{current: &activeTurn{emit: func(event agentbotv1.Event) error { events = append(events, event); return nil }}}}
	for _, update := range evidence.Updates {
		err := c.SessionUpdate(t.Context(), acp.SessionNotification{Update: acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{Used: update.Used, Size: update.Size, Meta: map[string]any{"fusion/context": update.Details}}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(events) == 0 || len(events) != len(evidence.Updates) {
		t.Fatal("真实用量流未完整投影")
	}
	for _, event := range events {
		if !agentbotv1.ValidContextUsage(event.ContextUsage) {
			t.Fatalf("真实快照不符合合同：%+v", event.ContextUsage)
		}
	}
	last := events[len(events)-1].ContextUsage
	if last.BreakdownStatus != "available" || !last.BreakdownEstimated || last.BreakdownUsedTokens != last.UsedTokens {
		t.Fatalf("真实终态明细丢失：%+v", last)
	}
	if _, err := time.Parse(time.RFC3339Nano, last.BreakdownObservedAt); err != nil {
		t.Fatal(err)
	}
	writeRealContextProjection(t, events)
}

func writeRealContextProjection(t *testing.T, events []agentbotv1.Event) {
	t.Helper()
	if path := os.Getenv("FUSION_REAL_CONTEXT_PROJECTED"); path != "" {
		encoded, err := json.MarshalIndent(events, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
