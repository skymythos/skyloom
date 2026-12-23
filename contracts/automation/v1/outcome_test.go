package automation

import (
	"strings"
	"testing"
	"time"
)

func TestFreezeValidatesDeliverTo(t *testing.T) {
	cases := []struct {
		name   string
		target *DeliverTarget
		ok     bool
	}{
		{"nil", nil, true},
		{"chat", &DeliverTarget{ExternalChatID: "oc_123"}, true},
		{"user", &DeliverTarget{ExternalUserID: "ou_123"}, true},
		{"platform direct", &DeliverTarget{PlatformBotID: "platform-bot-current", ExternalUserID: "ou_123"}, true},
		{"platform without user", &DeliverTarget{PlatformBotID: "platform-bot-current"}, false},
		{"platform chat", &DeliverTarget{PlatformBotID: "platform-bot-current", ExternalChatID: "oc_123"}, false},
		{"invalid platform", &DeliverTarget{PlatformBotID: "other", ExternalUserID: "ou_123"}, false},
		{"200 bytes", &DeliverTarget{ExternalChatID: strings.Repeat("a", 200)}, true},
		{"201 bytes", &DeliverTarget{ExternalChatID: strings.Repeat("a", 201)}, false},
		{"user 201 bytes", &DeliverTarget{ExternalUserID: strings.Repeat("a", 201)}, false},
		{"empty", &DeliverTarget{}, false},
		{"both", &DeliverTarget{ExternalChatID: "oc_123", ExternalUserID: "ou_123"}, false},
		{"newline", &DeliverTarget{ExternalChatID: "a\nb"}, false},
		{"nul", &DeliverTarget{ExternalChatID: "a\x00"}, false},
	}
	for _, c := range cases {
		def := testDefinition()
		def.DeliverTo = c.target
		if _, err := Freeze(def, nil); (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestRunConclusion(t *testing.T) {
	t0 := time.Unix(1000, 0)
	node := func(id, status string, at time.Time, result any) NodeResult {
		return NodeResult{ID: id, Status: status, FinishedAt: at, Output: map[string]any{"result": result}}
	}
	cases := []struct {
		name         string
		nodes        []NodeResult
		wantID, text string
	}{
		{"no nodes", nil, "", ""},
		{"none succeeded", []NodeResult{node("a", "failed", t0, "x")}, "", ""},
		{"latest wins", []NodeResult{node("a", NodeSucceeded, t0, "first"), node("b", NodeSucceeded, t0.Add(time.Second), "second")}, "b", "second"},
		{"latest first in list", []NodeResult{node("b", NodeSucceeded, t0.Add(time.Second), "second"), node("a", NodeSucceeded, t0, "first")}, "b", "second"},
		{"tie takes larger id", []NodeResult{node("b", NodeSucceeded, t0, "bb"), node("a", NodeSucceeded, t0, "aa")}, "b", "bb"},
		{"skips non-string", []NodeResult{node("a", NodeSucceeded, t0, "text"), node("b", NodeSucceeded, t0.Add(time.Second), 42)}, "a", "text"},
		{"no output", []NodeResult{{ID: "a", Status: NodeSucceeded, FinishedAt: t0}}, "", ""},
	}
	for _, c := range cases {
		id, text := Run{Nodes: c.nodes}.Conclusion()
		if id != c.wantID || text != c.text {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.name, id, text, c.wantID, c.text)
		}
	}
}

func TestRunNotificationSuppressed(t *testing.T) {
	for _, c := range []struct {
		name   string
		status string
		output map[string]any
		want   bool
	}{
		{"idle", "succeeded", map[string]any{"result": "无新交付", "notify": false}, true},
		{"delivery", "succeeded", map[string]any{"result": "已创建 PR", "notify": true}, false},
		{"legacy idle text", "succeeded", map[string]any{"result": "idle"}, false},
		{"wrong type", "succeeded", map[string]any{"result": "idle", "notify": "false"}, false},
		{"no conclusion", "succeeded", map[string]any{"notify": false}, false},
		{"failed", "failed", map[string]any{"result": "idle", "notify": false}, false},
		{"canceled", "canceled", map[string]any{"result": "idle", "notify": false}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := Run{Status: c.status, Nodes: []NodeResult{{ID: "execute", Status: NodeSucceeded, Output: c.output}}}
			if got := run.NotificationSuppressed(); got != c.want {
				t.Fatalf("suppressed=%v, want %v", got, c.want)
			}
		})
	}
	run := Run{Status: NodeSucceeded, Nodes: []NodeResult{
		{ID: "a", Status: NodeSucceeded, Output: map[string]any{"result": "扫描无变化", "notify": false}},
		{ID: "b", Status: NodeSucceeded, Output: map[string]any{"result": "后续已交付"}},
	}}
	if run.NotificationSuppressed() {
		t.Fatal("an earlier silent node suppressed the final conclusion")
	}
	run.Nodes[0].Output["notify"] = true
	run.Nodes[1].Output["notify"] = false
	if run.NotificationSuppressed() {
		t.Fatal("an idle branch hid another branch's progress")
	}
}

func TestTotalUsage(t *testing.T) {
	known := &Usage{InputTokens: 1, OutputTokens: 2, CostMicros: 10, CostKnown: true}
	unknown := &Usage{InputTokens: 3, OutputTokens: 4, CostMicros: 5}
	run := Run{Nodes: []NodeResult{{Usage: known}, {}, {Usage: unknown}}}
	if got := run.TotalUsage(); got == nil || *got != (Usage{InputTokens: 4, OutputTokens: 6, CostMicros: 15}) {
		t.Fatalf("total = %+v", got)
	}
	if *known != (Usage{InputTokens: 1, OutputTokens: 2, CostMicros: 10, CostKnown: true}) {
		t.Fatal("aggregation changed a node's usage")
	}
	if (Run{}).TotalUsage() != nil || (Run{Nodes: []NodeResult{{}}}).TotalUsage() != nil {
		t.Fatal("no usage must stay nil")
	}
}
