package automation

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestFreezeValidatesPolicy(t *testing.T) {
	cases := []struct {
		name   string
		policy *Policy
		ok     bool
	}{
		{"nil", nil, true},
		{"zero", &Policy{}, true},
		{"full", &Policy{TimeoutMinutes: 1440, BudgetUSD: 10000, WhenBusy: "queue"}, true},
		{"skip", &Policy{WhenBusy: "skip"}, true},
		{"concurrency negative", &Policy{MaxConcurrentRuns: -1}, false},
		{"concurrency too large", &Policy{MaxConcurrentRuns: 1001}, false},
		{"concurrency inherit", &Policy{MaxConcurrentRuns: 0}, true},
		{"concurrency custom", &Policy{MaxConcurrentRuns: 12}, true},
		{"timeout negative", &Policy{TimeoutMinutes: -1}, false},
		{"timeout too long", &Policy{TimeoutMinutes: 1441}, false},
		{"budget negative", &Policy{BudgetUSD: -0.01}, false},
		{"budget NaN", &Policy{BudgetUSD: math.NaN()}, false},
		{"budget Inf", &Policy{BudgetUSD: math.Inf(1)}, false},
		{"budget too high", &Policy{BudgetUSD: 10000.01}, false},
		{"whenBusy unknown", &Policy{WhenBusy: "drop"}, false},
	}
	for _, c := range cases {
		def := testDefinition()
		def.Policy = c.policy
		def.EnvironmentID = "env-a"
		if _, err := Freeze(def, nil); (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// 当前合同的零值策略摘要固定；非零策略必须改变摘要。
func TestZeroPolicyKeepsDigest(t *testing.T) {
	const golden = "eb78bd81e7dabbce53bcc1c316adc06e59b1ff84be3d0880b19e7d43a75767ae"
	revision, err := Freeze(testDefinition(), nil)
	if err != nil || revision.Digest != golden {
		t.Fatalf("digest changed: %s, %v", revision.Digest, err)
	}
	def := testDefinition()
	def.Policy = &Policy{BudgetUSD: 1}
	changed, err := Freeze(def, nil)
	if err != nil || changed.Digest == golden {
		t.Fatal("policy does not enter the digest")
	}
	if err = Verify(changed); err != nil {
		t.Fatal(err)
	}
}

func TestFreezeRejectsInvalidDefinitionHeader(t *testing.T) {
	mutations := map[string]func(*Definition){
		"no workspace":   func(d *Definition) { d.WorkspaceID = "" },
		"zero revision":  func(d *Definition) { d.Revision = 0 },
		"service class":  func(d *Definition) { d.ExecutionClass = "service" },
		"bad activation": func(d *Definition) { d.Activation = "cron" },
	}
	for name, mutate := range mutations {
		def := testDefinition()
		mutate(&def)
		if _, err := Freeze(def, nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestFreezeValidatesTrigger(t *testing.T) {
	cases := []struct {
		name    string
		trigger *Trigger
		ok      bool
	}{
		{"nil", nil, true},
		{"manual", &Trigger{Kind: TriggerManual}, true},
		{"webhook", &Trigger{Kind: TriggerWebhook}, true},
		{"schedule utc", &Trigger{Kind: TriggerSchedule, Cron: "0 9 * * *"}, true},
		{"schedule zone", &Trigger{Kind: TriggerSchedule, Cron: "0 9 * * 1-5", Timezone: "Asia/Shanghai"}, true},
		{"schedule six fields", &Trigger{Kind: TriggerSchedule, Cron: "0 0 9 * * *"}, false},
		{"schedule no cron", &Trigger{Kind: TriggerSchedule}, false},
		{"schedule named weekday", &Trigger{Kind: TriggerSchedule, Cron: "0 9 * * MON"}, false},
		{"schedule zero step", &Trigger{Kind: TriggerSchedule, Cron: "*/0 * * * *"}, false},
		{"schedule reversed range", &Trigger{Kind: TriggerSchedule, Cron: "0 18-9 * * *"}, false},
		{"schedule bad zone", &Trigger{Kind: TriggerSchedule, Cron: "0 9 * * *", Timezone: "Mars/Base"}, false},
		{"webhook with cron", &Trigger{Kind: TriggerWebhook, Cron: "0 9 * * *"}, false},
		{"manual with zone", &Trigger{Kind: TriggerManual, Timezone: "UTC"}, false},
		{"unknown", &Trigger{Kind: "im"}, false},
	}
	for _, c := range cases {
		def := testDefinition()
		def.Trigger = c.trigger
		if _, err := Freeze(def, nil); (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// 固定旧触发器编码及当前定义合同摘要，避免把 Hub 定义变更误判为触发器变更。
func TestLegacyTriggerEncodingAndCurrentDefinitionDigests(t *testing.T) {
	cases := map[string]struct {
		trigger *Trigger
		wire    string
		digest  string
	}{
		"manual":  {&Trigger{Kind: TriggerManual}, `{"kind":"manual"}`, "755b1a18c1863b62002c4271b18f1caff1029243ae0e472df1f88ca107fa2524"},
		"webhook": {&Trigger{Kind: TriggerWebhook}, `{"kind":"webhook"}`, "63fa8b5ee4c8c6daaab32cd65d6bfe7aadfd985cbbf2d11b07562d1a1a1e34d6"},
		"schedule": {
			&Trigger{Kind: TriggerSchedule, Cron: "0 9 * * 1-5", Timezone: "Asia/Shanghai"},
			`{"kind":"schedule","cron":"0 9 * * 1-5","timezone":"Asia/Shanghai"}`,
			"6da796ec267717ca033d1eac84ed3c319a127d1fa8489c2a4dc07b8d9e5ef0a5",
		},
	}
	for name, c := range cases {
		wire, err := json.Marshal(c.trigger)
		if err != nil || string(wire) != c.wire {
			t.Errorf("%s encoding = %s, %v; want %s", name, wire, err, c.wire)
		}
		def := testDefinition()
		def.Trigger = c.trigger
		revision, err := Freeze(def, nil)
		if err != nil || revision.Digest != c.digest {
			t.Errorf("%s digest = %s, %v; want %s", name, revision.Digest, err, c.digest)
		}
	}
}

// event 触发器必须给出合法的 Connector ID、1–64 个合法且去重的事件类型，
// 且不能带 Cron/时区；manual、webhook、schedule 不能带 event 专属字段。
func TestFreezeValidatesEventTrigger(t *testing.T) {
	cases := []struct {
		name    string
		trigger *Trigger
		ok      bool
	}{
		{"event minimal", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}}, true},
		{"event full", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push", "github.pull_request.opened"}, Subject: "acme/widgets", Mapping: map[string]string{"value": "title"}}, true},
		{"event max event types", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: eventTypesOfSize(64)}, true},
		{"event too many event types", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: eventTypesOfSize(65)}, false},
		{"event no event types", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com"}, false},
		{"event duplicate event types", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push", "github.push"}}, false},
		{"event uppercase event type", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"GitHub.Push"}}, false},
		{"event empty event type", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{""}}, false},
		{"event overlong event type", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{strings.Repeat("a", 101)}}, false},
		{"event missing connector", &Trigger{Kind: TriggerEvent, EventTypes: []string{"github.push"}}, false},
		{"event uppercase connector", &Trigger{Kind: TriggerEvent, ConnectorID: "GitHub-com", EventTypes: []string{"github.push"}}, false},
		{"event connector leading digit", &Trigger{Kind: TriggerEvent, ConnectorID: "1github", EventTypes: []string{"github.push"}}, false},
		{"event overlong connector", &Trigger{Kind: TriggerEvent, ConnectorID: "g" + strings.Repeat("a", 63), EventTypes: []string{"github.push"}}, false},
		{"event with cron", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Cron: "0 9 * * *"}, false},
		{"event with timezone", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Timezone: "UTC"}, false},
		{"event overlong subject", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Subject: strings.Repeat("s", 201)}, false},
		{"event overlong mapping path", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Mapping: map[string]string{"value": strings.Repeat("p", 201)}}, false},
		{"event empty mapping path", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Mapping: map[string]string{"value": ""}}, false},
		{"event too much mapping", &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Mapping: mappingOfSize(65)}, false},
		{"manual with connector", &Trigger{Kind: TriggerManual, ConnectorID: "github-com"}, false},
		{"manual with event types", &Trigger{Kind: TriggerManual, EventTypes: []string{"github.push"}}, false},
		{"webhook with subject", &Trigger{Kind: TriggerWebhook, Subject: "acme/widgets"}, false},
		{"webhook with mapping", &Trigger{Kind: TriggerWebhook, Mapping: map[string]string{"value": "title"}}, false},
		{"schedule with connector", &Trigger{Kind: TriggerSchedule, Cron: "0 9 * * *", ConnectorID: "github-com"}, false},
		{"unknown kind", &Trigger{Kind: "connector"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := testDefinition()
			def.Trigger = c.trigger
			if _, err := Freeze(def, nil); (err == nil) != c.ok {
				t.Fatalf("err=%v, want ok=%v", err, c.ok)
			}
		})
	}
}

// eventTypesOfSize 返回 n 个互不相同的合法事件类型。
func eventTypesOfSize(n int) []string {
	types := make([]string, 0, n)
	for len(types) < n {
		types = append(types, fmt.Sprintf("github.event_%02d", len(types)))
	}
	return types
}

// mappingOfSize 返回 n 个互不相同的合法参数映射。
func mappingOfSize(n int) map[string]string {
	mapping := make(map[string]string, n)
	for len(mapping) < n {
		mapping[fmt.Sprintf("param_%02d", len(mapping))] = "title"
	}
	return mapping
}
