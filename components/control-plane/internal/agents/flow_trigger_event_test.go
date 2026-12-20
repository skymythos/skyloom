package agentsservice

import (
	"context"
	"errors"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// eventTriggerDefinition 返回带 event 触发器的定义，用于纯函数与发布前检查的用例。
func eventTriggerDefinition(trigger *automation.Trigger) automation.Definition {
	def := definition()
	def.Trigger = trigger
	if trigger != nil && trigger.Kind == automation.TriggerEvent {
		def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets"}}
		if trigger.Subject == "" {
			trigger.Subject = "acme/widgets"
		}
	}
	return def
}

// TestEventSubscriptionIDIsStableAndBounded 覆盖派生订阅 ID 的稳定性、唯一性与长度上限：
// 同一 (definition, connector, type) 必须稳定命中同一行；三个输入任一变化都要换 ID；
// definition ID 很长时截断可读部分，但摘要仍覆盖完整 ID，不会合并两个定义。
func TestEventSubscriptionIDIsStableAndBounded(t *testing.T) {
	first := eventSubscriptionID("triage", "github-com", "github.pull_request.opened")
	if again := eventSubscriptionID("triage", "github-com", "github.pull_request.opened"); again != first {
		t.Fatalf("unstable id: %q != %q", again, first)
	}
	if !strings.HasPrefix(first, "flow-triage-evt-") || len(first) > maxFlowSubscriptionIDLen {
		t.Fatalf("id = %q", first)
	}
	changed := map[string]string{
		"event type": eventSubscriptionID("triage", "github-com", "github.push"),
		"connector":  eventSubscriptionID("triage", "gitlab-com", "github.pull_request.opened"),
		"definition": eventSubscriptionID("other", "github-com", "github.pull_request.opened"),
	}
	for name, id := range changed {
		if id == first {
			t.Fatalf("%s does not change the id %q", name, first)
		}
	}
	long := strings.Repeat("a", 100)
	bounded := eventSubscriptionID(long, "github-com", "github.push")
	if len(bounded) != maxFlowSubscriptionIDLen || !strings.HasPrefix(bounded, "flow-"+strings.Repeat("a", 82)+"-evt-") {
		t.Fatalf("bounded id = %q", bounded)
	}
	if other := eventSubscriptionID(strings.Repeat("a", 99)+"b", "github-com", "github.push"); other == bounded {
		t.Fatal("truncated definition ids share one subscription id")
	}
	if sanitized := eventSubscriptionID("bad/id with spaces", "github-com", "github.push"); strings.ContainsAny(sanitized, "/ ") {
		t.Fatalf("unsanitized id = %q", sanitized)
	}
}

// TestNormalizedEventTypesDedupesAndSorts 覆盖同步前的规范化：去重、排序、去掉空白项，
// 使重复发布与事件类型顺序不影响目标订阅集合。
func TestNormalizedEventTypesDedupesAndSorts(t *testing.T) {
	got := normalizedEventTypes([]string{"github.push", " github.issues.opened ", "github.push", ""})
	want := []string{"github.issues.opened", "github.push"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("normalized = %#v, want %#v", got, want)
	}
	if empty := normalizedEventTypes(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("nil event types = %#v", empty)
	}
}

// TestEventFlowSubscriptionsDescribeTheDerivedSet 覆盖 event 触发器的目标订阅集合：
// 每个 (connectorId, eventType) 一条启用的派生订阅，来源由 provider 决定，执行身份是发布者，
// 参数映射与主题来自触发器。
func TestEventFlowSubscriptionsDescribeTheDerivedSet(t *testing.T) {
	trigger := &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com",
		EventTypes: []string{"github.push", "github.pull_request.opened", "github.push"}, Subject: "acme/widgets",
		Mapping: map[string]string{"value": "title"}}
	def := eventTriggerDefinition(trigger)
	def.Revision = 3
	subs := eventFlowSubscriptions("github", flowAdmin(), def)
	if len(subs) != 2 {
		t.Fatalf("subscriptions = %#v", subs)
	}
	for i, sub := range subs {
		eventType := []string{"github.pull_request.opened", "github.push"}[i]
		if sub.ID != eventSubscriptionID("cowork-definition", "github-com", eventType) ||
			sub.Source != "connector:github:github-com" || sub.Type != eventType || sub.Subject != "acme/widgets" ||
			sub.DefinitionID != "cowork-definition" || sub.Revision != 3 || sub.CreatedBy != "member" ||
			!sub.Enabled || !sub.Derived || sub.Mapping["value"] != "title" || sub.Inputs == nil {
			t.Fatalf("subscription %d = %#v", i, sub)
		}
	}
}

// eventConnectorService 返回带根密钥和 Connector 目录端口的服务，用于发布前检查。
func eventConnectorService(connectors ConnectorEventLookup) *Service {
	secret, _ := GlobalConnectorEventSecret(flowRoot, "github-com", "github")
	return &Service{Webhooks: FlowWebhooks{RootSecret: flowRoot}, Connectors: connectors,
		EventSettings: enabledConnectorWebhookSettings{}, EventEvidence: fakeVerificationLookup{value: ConnectorEventVerification{
			Provider: "github", SecretFingerprint: ConnectorEventSecretFingerprint(secret)}, found: true}}
}

// TestCheckFlowTriggerForEvent 覆盖发布前的 event 检查：根密钥、Connector 存在且启用，
// 以及 mapping 的键必须是流程参数且不是状态参数。manual/webhook 的既有规则保持不变。
func TestCheckFlowTriggerForEvent(t *testing.T) {
	known := fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}}
	trigger := func(mutate func(*automation.Trigger)) automation.Definition {
		value := &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com",
			EventTypes: []string{"github.push"}, Mapping: map[string]string{"value": "title"}}
		if mutate != nil {
			mutate(value)
		}
		return eventTriggerDefinition(value)
	}
	lookupFailure := errors.New("connector repository is unavailable")
	cases := []struct {
		name    string
		service *Service
		def     automation.Definition
		want    error
	}{
		{"valid", eventConnectorService(known), trigger(nil), nil},
		{"manual", eventConnectorService(known), eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerManual}), nil},
		{"webhook without root secret", &Service{Connectors: known}, eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerWebhook}), ErrUnavailable},
		{"event without root secret", &Service{Connectors: known}, trigger(nil), ErrUnavailable},
		{"event without connector port", eventConnectorService(nil), trigger(nil), ErrUnavailable},
		{"unknown connector", eventConnectorService(known), trigger(func(t *automation.Trigger) { t.ConnectorID = "unknown-com" }), ErrInvalid},
		{"disabled webhook", func() *Service {
			s := eventConnectorService(known)
			s.EventSettings = disabledConnectorWebhookSettings{}
			return s
		}(), trigger(nil), ErrInvalid},
		{"disabled connector", eventConnectorService(fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}, disabled: map[string]bool{"github-com": true}}), trigger(nil), ErrInvalid},
		{"unknown mapping parameter", eventConnectorService(known), trigger(func(t *automation.Trigger) { t.Mapping = map[string]string{"missing": "title"} }), ErrInvalid},
		{"state mapping parameter", eventConnectorService(known), func() automation.Definition {
			def := trigger(nil)
			def.State = &automation.StateBinding{From: "worknode:agent:value", Input: "value"}
			return def
		}(), ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.service.checkFlowTrigger(t.Context(), tc.def)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	// 目录查询失败不能被伪装成“Connector 不存在”，否则运维无法区分配置错误与依赖故障。
	if err := eventConnectorService(fakeConnectorEventLookup{err: lookupFailure}).checkFlowTrigger(t.Context(), trigger(nil)); !errors.Is(err, lookupFailure) {
		t.Fatalf("lookup failure = %v", err)
	}
}

func TestCheckFlowTriggerRequiresBoundGitHubRepository(t *testing.T) {
	service := eventConnectorService(fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}})
	makeDefinition := func() automation.Definition {
		return eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Subject: "acme/widgets"})
	}
	for name, mutate := range map[string]func(*automation.Definition){
		"missing repository": func(d *automation.Definition) { d.Repositories = nil },
		"other connector":    func(d *automation.Definition) { d.Repositories[0].ConnectorID = "other" },
		"other repository":   func(d *automation.Definition) { d.Repositories[0].URL = "https://github.com/acme/other" },
		"invalid URL":        func(d *automation.Definition) { d.Repositories[0].URL = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			def := makeDefinition()
			mutate(&def)
			if err := service.checkFlowTrigger(t.Context(), def); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// fakeVerificationLookup 是配置验证标记的内存实现；err 非空时模拟仓储故障。
type fakeVerificationLookup struct {
	value ConnectorEventVerification
	found bool
	err   error
}

func (f fakeVerificationLookup) ConnectorEventVerification(context.Context, string, string) (ConnectorEventVerification, bool, error) {
	return f.value, f.found, f.err
}

// TestCheckFlowTriggerRequiresVerifiedDelivery 断言“Connector 启用”不等于“Webhook
// 已配置”：发布必须看到当前派生密钥指纹的验证标记，provider 不一致或旧指纹都拒绝。
func TestCheckFlowTriggerRequiresVerifiedDelivery(t *testing.T) {
	known := fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}}
	def := &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com",
		EventTypes: []string{"github.push"}, Mapping: map[string]string{"value": "title"}}
	definition := eventTriggerDefinition(def)
	secret, err := GlobalConnectorEventSecret(flowRoot, "github-com", "github")
	if err != nil {
		t.Fatal(err)
	}
	valid := ConnectorEventVerification{Provider: "github", SecretFingerprint: ConnectorEventSecretFingerprint(secret)}
	connectorFailure := errors.New("connector directory unavailable")
	for name, tc := range map[string]struct {
		lookup ConnectorEventVerificationLookup
		want   error
	}{
		"missing evidence dependency": {nil, ErrUnavailable},
		"no evidence":                 {fakeVerificationLookup{}, ErrInvalid},
		"wrong provider":              {fakeVerificationLookup{value: ConnectorEventVerification{Provider: "linear", SecretFingerprint: valid.SecretFingerprint}, found: true}, ErrInvalid},
		"rotated secret":              {fakeVerificationLookup{value: ConnectorEventVerification{Provider: "github", SecretFingerprint: strings.Repeat("f", 64)}, found: true}, ErrInvalid},
		"verified":                    {fakeVerificationLookup{value: valid, found: true}, nil},
		"evidence failure":            {fakeVerificationLookup{err: connectorFailure}, connectorFailure},
	} {
		t.Run(name, func(t *testing.T) {
			service := eventConnectorService(known)
			service.EventEvidence = tc.lookup
			err := service.checkFlowTrigger(t.Context(), definition)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// resumeStore 只实现恢复校验读取的最新发布版本。
type resumeStore struct {
	Store
	revision automation.Revision
	err      error
}

func (s resumeStore) LatestRevision(context.Context, string, string) (automation.Revision, error) {
	return s.revision, s.err
}

// resumeLifecycle 记录 SetPaused 是否被调用；其余方法不会被恢复校验使用。
type resumeLifecycle struct {
	LifecycleStore
	setCalls int
}

func (l *resumeLifecycle) SetPaused(context.Context, string, string, bool) error {
	l.setCalls++
	return nil
}

func (l *resumeLifecycle) GetFlow(context.Context, string, string) (FlowRecord, error) {
	return FlowRecord{}, nil
}

// TestSetPausedResumeRechecksEventReadiness 断言恢复已发布的 event 编排会重新检查
// 触发入口；未发布草稿的恢复只改暂停标记，因此不要求验证证据。
func TestSetPausedResumeRechecksEventReadiness(t *testing.T) {
	known := fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}}
	secret, err := GlobalConnectorEventSecret(flowRoot, "github-com", "github")
	if err != nil {
		t.Fatal(err)
	}
	verified := fakeVerificationLookup{
		value: ConnectorEventVerification{Provider: "github", SecretFingerprint: ConnectorEventSecretFingerprint(secret)},
		found: true,
	}
	revision, err := automation.Freeze(func() automation.Definition {
		def := eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerEvent,
			ConnectorID: "github-com", EventTypes: []string{"github.push"}, Mapping: map[string]string{"value": "title"}})
		def.Revision = 1
		return def
	}(), nil)
	if err != nil {
		t.Fatal(err)
	}
	service := func(store Store, evidence ConnectorEventVerificationLookup) *Service {
		return &Service{Webhooks: FlowWebhooks{RootSecret: flowRoot}, Connectors: known, EventSettings: enabledConnectorWebhookSettings{}, EventEvidence: evidence, Store: store}
	}
	t.Run("verified resume is allowed", func(t *testing.T) {
		lifecycle := &resumeLifecycle{}
		svc := service(resumeStore{revision: revision}, verified)
		svc.Lifecycle = lifecycle
		if _, err := svc.SetPaused(t.Context(), flowAdmin(), "w", "triage", false); err != nil {
			t.Fatal(err)
		}
		if lifecycle.setCalls != 1 {
			t.Fatalf("SetPaused calls = %d", lifecycle.setCalls)
		}
	})
	t.Run("unverified resume is refused", func(t *testing.T) {
		lifecycle := &resumeLifecycle{}
		svc := service(resumeStore{revision: revision}, fakeVerificationLookup{})
		svc.Lifecycle = lifecycle
		if _, err := svc.SetPaused(t.Context(), flowAdmin(), "w", "triage", false); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
		if lifecycle.setCalls != 0 {
			t.Fatalf("SetPaused calls = %d", lifecycle.setCalls)
		}
	})
	t.Run("revision lookup failure refuses resume", func(t *testing.T) {
		lifecycle := &resumeLifecycle{}
		failure := errors.New("revision store unavailable")
		svc := service(resumeStore{err: failure}, verified)
		svc.Lifecycle = lifecycle
		if _, err := svc.SetPaused(t.Context(), flowAdmin(), "w", "triage", false); !errors.Is(err, failure) {
			t.Fatalf("err = %v, want revision failure", err)
		}
		if lifecycle.setCalls != 0 {
			t.Fatalf("SetPaused calls = %d", lifecycle.setCalls)
		}
	})
	t.Run("missing revision dependency refuses resume", func(t *testing.T) {
		lifecycle := &resumeLifecycle{}
		svc := service(nil, verified)
		svc.Lifecycle = lifecycle
		if _, err := svc.SetPaused(t.Context(), flowAdmin(), "w", "triage", false); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
		if lifecycle.setCalls != 0 {
			t.Fatalf("SetPaused calls = %d", lifecycle.setCalls)
		}
	})
	t.Run("never published draft resume is allowed", func(t *testing.T) {
		lifecycle := &resumeLifecycle{}
		svc := service(resumeStore{err: ErrNotFound}, fakeVerificationLookup{})
		svc.Lifecycle = lifecycle
		if _, err := svc.SetPaused(t.Context(), flowAdmin(), "w", "draft", false); err != nil {
			t.Fatal(err)
		}
		if lifecycle.setCalls != 1 {
			t.Fatalf("SetPaused calls = %d", lifecycle.setCalls)
		}
	})
}

// TestEventTriggerViewFallsBackWithoutConnector 覆盖触发器视图在 Connector 目录不可用时的降级：
// 仍返回入口路径与事件类型，只是不返回密钥。完整的管理员 secret 断言在 Postgres 用例中。
func TestEventTriggerViewFallsBackWithoutConnector(t *testing.T) {
	trigger := &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}}
	service := &Service{Webhooks: FlowWebhooks{BaseURL: "https://fusion.example/"}}
	view := FlowTriggerView{Kind: automation.TriggerEvent}
	if err := service.eventTriggerView(context.Background(), flowAdmin(), "w", trigger, &view); err != nil {
		t.Fatal(err)
	}
	if view.ConnectorID != "github-com" || len(view.EventTypes) != 1 || view.EventTypes[0] != "github.push" ||
		view.WebhookURL != "https://fusion.example/hooks/connectors/github-com" || view.Secret != "" {
		t.Fatalf("view = %#v", view)
	}
}

// TestFlowEventIngressDoesNotUseFlowEntries 确认 event 触发器不会派生本地 Webhook/定时入口，
// 它只由 Connector 入口驱动，避免两套入口同时接受同一触发。
func TestFlowEventIngressDoesNotUseFlowEntries(t *testing.T) {
	if _, ok := flowEntryFor(&automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}}); ok {
		t.Fatal("event trigger derived a flow ingress entry")
	}
	for _, trigger := range []*automation.Trigger{{Kind: automation.TriggerWebhook}, {Kind: automation.TriggerSchedule, Cron: "0 9 * * *"}} {
		if entry, ok := flowEntryFor(trigger); !ok || entry == (flowEntry{}) {
			t.Fatalf("legacy entry for %q = %#v %v", trigger.Kind, entry, ok)
		}
	}
}

type failingWebhookSettings struct{ err error }

func (f failingWebhookSettings) WebhookSettings(context.Context, string) (ConnectorWebhookSettings, error) {
	return ConnectorWebhookSettings{}, f.err
}

func TestCheckFlowTriggerProviderAndSettingsFailures(t *testing.T) {
	known := fakeConnectorEventLookup{providers: map[string]string{"github-com": "github", "linear-com": "linear"}}
	t.Run("event type provider mismatch", func(t *testing.T) {
		def := eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"linear.issue.create"}})
		if err := eventConnectorService(known).checkFlowTrigger(t.Context(), def); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("non GitHub filters", func(t *testing.T) {
		def := eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "linear-com", EventTypes: []string{"linear.issue.create"}, Filters: &automation.EventFilters{Branch: "main"}})
		if err := eventConnectorService(known).checkFlowTrigger(t.Context(), def); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("settings dependency unavailable", func(t *testing.T) {
		def := eventTriggerDefinition(&automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}})
		svc := eventConnectorService(known)
		svc.EventSettings = nil
		if err := svc.checkFlowTrigger(t.Context(), def); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
		failure := errors.New("settings store unavailable")
		svc.EventSettings = failingWebhookSettings{failure}
		if err := svc.checkFlowTrigger(t.Context(), def); !errors.Is(err, failure) {
			t.Fatalf("err = %v", err)
		}
	})
}
