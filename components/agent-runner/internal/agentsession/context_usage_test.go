package agentsession

import (
	"encoding/json"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestSessionUpdateForwardsContextUsage(t *testing.T) {
	t.Parallel()
	var events []agentbotv1.Event
	at := &activeTurn{emit: func(event agentbotv1.Event) error { events = append(events, event); return nil }}
	c := &client{runtime: &runtime{current: at}}
	var notification acp.SessionNotification
	if err := json.Unmarshal([]byte(`{"sessionId":"native","update":{"sessionUpdate":"usage_update","used":42000,"size":200000}}`), &notification); err != nil {
		t.Fatal(err)
	}
	if err := c.SessionUpdate(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != "usage" {
		t.Fatalf("原生上下文统计未转发，收到事件：%+v", events)
	}
	encoded, _ := json.Marshal(events[0])
	var projected struct {
		ContextUsage *struct {
			UsedTokens     int
			CapacityTokens int
		}
	}
	if err := json.Unmarshal(encoded, &projected); err != nil {
		t.Fatal(err)
	}
	if projected.ContextUsage == nil || projected.ContextUsage.UsedTokens != 42000 || projected.ContextUsage.CapacityTokens != 200000 {
		t.Fatalf("上下文使用/容量丢失：%s", encoded)
	}
}

func TestSessionUpdateForwardsDetailedModelCallUsageAndReportedCost(t *testing.T) {
	t.Parallel()
	var events []agentbotv1.Event
	c := &client{runtime: &runtime{current: &activeTurn{emit: func(event agentbotv1.Event) error { events = append(events, event); return nil }}}}
	var notification acp.SessionNotification
	raw := `{"sessionId":"native","update":{"sessionUpdate":"usage_update","used":31,"size":200000,"cost":{"amount":0.0012,"currency":"USD"},"_meta":{"fusion/usage":{"schemaVersion":1,"scope":"model_call","inputTokens":20,"outputTokens":6,"reasoningTokens":2,"cacheReadTokens":5,"cacheWriteTokens":0,"reasoningIncludedInOutput":true}}}}`
	if err := json.Unmarshal([]byte(raw), &notification); err != nil {
		t.Fatal(err)
	}
	if err := c.SessionUpdate(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events=%+v", events)
	}
	e := events[0]
	if e.InputTokens != 20 || e.OutputTokens != 6 || e.ReasoningTokens != 2 || e.CacheReadTokens != 5 || e.UsageScope != "model_call" || !e.ReasoningIncludedInOutput || e.ReportedCostUSD == nil || *e.ReportedCostUSD != 0.0012 {
		t.Fatalf("detailed usage=%+v", e)
	}
}

func TestSessionUpdateForwardsOnlyConsistentContextBreakdown(t *testing.T) {
	t.Parallel()
	var events []agentbotv1.Event
	c := &client{runtime: &runtime{current: &activeTurn{emit: func(event agentbotv1.Event) error { events = append(events, event); return nil }}}}
	for _, segments := range []string{
		`[{"category":"system_prompt","tokens":60},{"category":"user_messages","tokens":40}]`,
		`[{"category":"system_prompt","tokens":60},{"category":"user_messages","tokens":39}]`,
		`[{"category":"system_prompt","tokens":60},{"category":"secret","tokens":40}]`,
		`[{"category":"system_prompt","tokens":50},{"category":"system_prompt","tokens":50}]`,
		`[{"category":"system_prompt","tokens":101},{"category":"tools","tokens":-1}]`,
	} {
		var notification acp.SessionNotification
		raw := `{"sessionId":"native","update":{"sessionUpdate":"usage_update","used":100,"size":1000,"_meta":{"fusion/context":{"schemaVersion":1,"segments":` + segments + `}}}}`
		if err := json.Unmarshal([]byte(raw), &notification); err != nil {
			t.Fatal(err)
		}
		if err := c.SessionUpdate(t.Context(), notification); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 5 {
		t.Fatalf("events=%+v", events)
	}
	if got := events[0].ContextUsage.Breakdown; len(got) != 2 || got[0] != (agentbotv1.ContextUsageSegment{Category: "system_prompt", Tokens: 60}) {
		t.Fatalf("有效明细丢失：%+v", got)
	}
	for _, event := range events[1:] {
		if event.ContextUsage == nil || event.ContextUsage.UsedTokens != 100 || event.ContextUsage.Breakdown != nil {
			t.Fatalf("无效明细必须丢弃且保留总量：%+v", event.ContextUsage)
		}
	}
}

func TestSessionContextUsageKeepsSnapshotsSeparateFromBilling(t *testing.T) {
	t.Parallel()
	var events []agentbotv1.Event
	c := &client{runtime: &runtime{current: &activeTurn{emit: func(event agentbotv1.Event) error { events = append(events, event); return nil }}}}
	for _, usage := range []acp.SessionUsageUpdate{{Used: 42000, Size: 200000}, {Used: 12000, Size: 200000}, {Used: 0, Size: 200000}, {Used: -1, Size: 200000}, {Used: 10, Size: -1}, {Used: 50, Size: 0}} {
		if err := c.SessionUpdate(t.Context(), acp.SessionNotification{Update: acp.SessionUpdate{UsageUpdate: &usage}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 4 {
		t.Fatalf("无效统计应忽略，收到：%+v", events)
	}
	for index, expected := range []int{42000, 12000, 0, 50} {
		event := events[index]
		if event.ContextUsage == nil || event.ContextUsage.UsedTokens != expected || event.InputTokens != 0 || event.OutputTokens != 0 {
			t.Fatalf("快照被累加或混入计费：%+v", event)
		}
	}
	if events[3].ContextUsage.CapacityTokens != 0 {
		t.Fatal("未知容量不能伪造")
	}
}
