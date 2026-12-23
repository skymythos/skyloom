package agentsservice

import (
	"errors"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// eventTriggerFixture 返回装配了 Connector 目录端口、根密钥和对外地址的事件队列。
// Connector 目录用固定实现：它覆盖发布前的 provider 解析，不依赖 git_connectors 表。
func eventTriggerFixture(t *testing.T) *EventQueue {
	t.Helper()
	q, _ := flowTriggerFixture(t)
	q.Service.Connectors = fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}}
	q.Service.Webhooks = FlowWebhooks{RootSecret: flowRoot, BaseURL: "https://fusion.example/"}
	q.Service.EventSettings = enabledConnectorWebhookSettings{}
	// 发布/保存当前版本要求 Connector 已有当前派生密钥下的成功投递证据。
	// fixture 直接写入验证标记，避免每个事件用例都先模拟一次 Webhook ping。
	secret, err := GlobalConnectorEventSecret(flowRoot, "github-com", "github")
	if err != nil {
		t.Fatal(err)
	}
	if err = q.RecordConnectorEventVerification(t.Context(), GlobalConnectorEventScope, "github-com", "github", ConnectorEventSecretFingerprint(secret)); err != nil {
		t.Fatal(err)
	}
	return q
}

// eventDefinition 返回带 event 触发器的定义；subject 与 mapping 使用固定值，
// 让路由用例可以断言主题过滤和参数映射。
func eventDefinition(id string, eventTypes ...string) automation.Definition {
	def := definition()
	def.ID = id
	def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets"}}
	def.Trigger = &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com",
		EventTypes: eventTypes, Subject: "acme/widgets", Mapping: map[string]string{"value": "title"}}
	return def
}

// publishDefinition 保存并发布一个定义，返回发布后的 revision。
func publishDefinition(t *testing.T, q *EventQueue, def automation.Definition) automation.Revision {
	t.Helper()
	current, err := q.Store.GetDefinition(t.Context(), def.WorkspaceID, def.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	saved, err := q.Service.Save(t.Context(), flowAdmin(), def, current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := q.Service.Publish(t.Context(), flowAdmin(), def.WorkspaceID, def.ID, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

// eventSubscriptions 返回工作区中派生的事件订阅，按 ID 排序（Subscriptions 本身有序）。
func eventSubscriptions(t *testing.T, q *EventQueue, workspace string) map[string]automation.Subscription {
	t.Helper()
	subs, err := q.Subscriptions(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]automation.Subscription, len(subs))
	for _, sub := range subs {
		byID[sub.ID] = sub
	}
	return byID
}

// verifyDerivedSubscription 断言派生订阅的固定字段：来源、定义、执行身份、主题、映射与派生标记。
func verifyDerivedSubscription(t *testing.T, sub automation.Subscription, revision automation.Revision) {
	t.Helper()
	if sub.WorkspaceID != "w" || sub.Source != "connector:github:github-com" || sub.Subject != "acme/widgets" ||
		sub.DefinitionID != "triage" || sub.Revision != revision.Definition.Revision || sub.CreatedBy != "member" ||
		!sub.Derived || sub.Mapping["value"] != "title" || sub.Inputs == nil {
		t.Fatalf("derived subscription = %#v", sub)
	}
}

// TestPostgresEventTriggerPublicationSyncsDerivedSubscriptions 覆盖发布同步：每个事件类型一条
// 派生订阅；重复发布同一 revision 代次不变；缩减事件类型后多余订阅停用且代次加一；
// 切换到 manual 后全部派生订阅停用；用户手工订阅不受集合清理影响。
func TestPostgresEventTriggerPublicationSyncsDerivedSubscriptions(t *testing.T) {
	q := eventTriggerFixture(t)
	revision := publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened", "github.push"))
	subs := eventSubscriptions(t, q, "w")
	if len(subs) != 2 {
		t.Fatalf("subscriptions = %#v", subs)
	}
	for eventType, sub := range map[string]automation.Subscription{
		"github.pull_request.opened": subs[eventSubscriptionID("triage", "github-com", "github.pull_request.opened")],
		"github.push":                subs[eventSubscriptionID("triage", "github-com", "github.push")],
	} {
		verifyDerivedSubscription(t, sub, revision)
		if sub.Type != eventType || !sub.Enabled || sub.Generation != 1 {
			t.Fatalf("subscription %q = %#v", eventType, sub)
		}
	}
	if _, err := q.Service.Publish(t.Context(), flowAdmin(), "w", "triage", revision.Definition.Revision); err != nil {
		t.Fatal(err)
	}
	if again := eventSubscriptions(t, q, "w"); again[eventSubscriptionID("triage", "github-com", "github.push")].Generation != 1 {
		t.Fatal("republishing the same revision changed the generation")
	}

	// 用户手工订阅同样指向 triage：集合清理必须保留它。
	manual, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), automation.Subscription{ID: "user-hook",
		WorkspaceID: "w", Enabled: true, Source: "user:external", Type: "request", DefinitionID: "triage",
		Revision: revision.Definition.Revision, Mapping: map[string]string{"value": "title"}}, 0)
	if err != nil {
		t.Fatal(err)
	}

	shrunk := publishDefinition(t, q, eventDefinition("triage", "github.push"))
	subs = eventSubscriptions(t, q, "w")
	kept, removed := subs[eventSubscriptionID("triage", "github-com", "github.push")], subs[eventSubscriptionID("triage", "github-com", "github.pull_request.opened")]
	verifyDerivedSubscription(t, kept, shrunk)
	if !kept.Enabled || kept.Generation != 2 {
		t.Fatalf("kept subscription = %#v", kept)
	}
	if removed.Enabled || removed.Generation != 2 {
		t.Fatalf("removed subscription = %#v", removed)
	}
	if sub := subs[manual.ID]; !sub.Enabled || sub.Generation != 1 {
		t.Fatalf("manual subscription was touched = %#v", sub)
	}

	manualDef := definition()
	manualDef.ID, manualDef.Trigger = "triage", &automation.Trigger{Kind: automation.TriggerManual}
	publishDefinition(t, q, manualDef)
	for id, sub := range eventSubscriptions(t, q, "w") {
		if sub.Derived && sub.Enabled {
			t.Fatalf("derived subscription %q still enabled after switching to manual", id)
		}
	}
}

// TestPostgresEventTriggerKindSwitchesDisableTheOldIngress 覆盖触发方式切换：webhook→event
// 停用旧的 flow-<id> 单订阅；event→webhook 停用全部派生事件订阅并重新启用单订阅。
func TestPostgresEventTriggerKindSwitchesDisableTheOldIngress(t *testing.T) {
	q := eventTriggerFixture(t)
	webhook := definition()
	webhook.ID, webhook.Trigger = "triage", &automation.Trigger{Kind: automation.TriggerWebhook}
	publishDefinition(t, q, webhook)
	if sub := eventSubscriptions(t, q, "w")[flowSubscriptionID("triage")]; !sub.Enabled || sub.Generation != 1 {
		t.Fatalf("webhook subscription = %#v", sub)
	}

	event := publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened"))
	subs := eventSubscriptions(t, q, "w")
	flow := subs[flowSubscriptionID("triage")]
	if flow.Enabled || flow.Generation != 2 {
		t.Fatalf("webhook subscription after event = %#v", flow)
	}
	verifyDerivedSubscription(t, subs[eventSubscriptionID("triage", "github-com", "github.pull_request.opened")], event)

	publishDefinition(t, q, webhook)
	subs = eventSubscriptions(t, q, "w")
	for id, sub := range subs {
		if sub.Derived && sub.Enabled {
			t.Fatalf("derived subscription %q survived webhook republication", id)
		}
	}
	if flow = subs[flowSubscriptionID("triage")]; !flow.Enabled || flow.Source != "webhook:w/triage" {
		t.Fatalf("webhook subscription after switch back = %#v", flow)
	}
}

// TestPostgresEventTriggerRejectsUnusableConnectors 覆盖发布前的拒绝：未知 Connector、
// 根密钥缺失都不会写入新 revision。
func TestPostgresEventTriggerRejectsUnusableConnectors(t *testing.T) {
	q := eventTriggerFixture(t)
	def := eventDefinition("triage", "github.push")
	def.Trigger.ConnectorID = "unknown-com"
	def.Repositories[0].ConnectorID = "unknown-com"
	current, err := q.Store.GetDefinition(t.Context(), "w", "triage")
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	saved, err := q.Service.Save(t.Context(), flowAdmin(), def, current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Service.Publish(t.Context(), flowAdmin(), "w", "triage", saved.Revision); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown connector publication = %v", err)
	}
	if _, err = q.Store.LatestRevision(t.Context(), "w", "triage"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected publication was stored: %v", err)
	}
	q.Service.Webhooks = FlowWebhooks{}
	if _, err = q.Service.Publish(t.Context(), flowAdmin(), "w", "triage", saved.Revision); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("publication without a root secret = %v", err)
	}
}

// TestPostgresEventTriggerCreatesARun 覆盖事件触发链路：Connector 事件入队 → 路由快照派生
// 订阅 → 准入创建 Run；Run 冻结 event 身份，参数按 mapping 注入。主题不匹配的事件不路由。
func TestPostgresEventTriggerCreatesARun(t *testing.T) {
	q := eventTriggerFixture(t)
	publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened"))
	event := automation.Event{ID: "delivery-1", WorkspaceID: GlobalConnectorEventScope, DeliveryDigest: strings.Repeat("a", 64), Source: "connector:github:github-com",
		Type: "github.pull_request.opened", Subject: "acme/widgets", OccurredAt: time.Now().UTC(),
		Data: map[string]any{"title": "Add widget", "number": 7}}
	if _, err := q.Accept(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	if _, err := q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := q.Receipt(t.Context(), "w", event.Source, event.ID)
	if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" || receipt.Routes[0].RunID == "" {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	run, err := q.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if err != nil || run.Trigger == nil {
		t.Fatalf("run = %#v, %v", run, err)
	}
	if run.Trigger.Kind != "event" || run.Trigger.EventID != event.ID || run.Trigger.Source != event.Source ||
		run.Trigger.Type != event.Type || run.Inputs["value"] != "Add widget" || run.CreatedBy != "member" || run.Revision != 1 {
		t.Fatalf("run = %#v", run)
	}

	unmatched := event
	unmatched.ID, unmatched.Subject = "delivery-2", "other/repo"
	if _, err = q.Accept(t.Context(), unmatched); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	if _, err = q.Receipt(t.Context(), "w", unmatched.Source, unmatched.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unmatched workspace receipt = %v, want ErrNotFound", err)
	}
	if receipt, err = q.Receipt(t.Context(), GlobalConnectorEventScope, unmatched.Source, unmatched.ID); err != nil || len(receipt.Routes) != 0 {
		t.Fatalf("unmatched global receipt = %#v, %v", receipt, err)
	}
}

// TestPostgresEventTriggerAdmissionRechecksLifecycle 覆盖准入复核：定义在路由快照后暂停 →
// canceled/definition_paused；订阅被停用 → canceled/subscription_disabled；忙时策略 skip →
// skipped/skipped_busy 且不再创建 Run。
func TestPostgresEventTriggerAdmissionRechecksLifecycle(t *testing.T) {
	event := func(id string) automation.Event {
		return automation.Event{ID: id, WorkspaceID: GlobalConnectorEventScope, DeliveryDigest: strings.Repeat("a", 64), Source: "connector:github:github-com",
			Type: "github.pull_request.opened", Subject: "acme/widgets", OccurredAt: time.Now().UTC(),
			Data: map[string]any{"title": "Add widget"}}
	}
	t.Run("paused definition cancels the route", func(t *testing.T) {
		q := eventTriggerFixture(t)
		publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened"))
		if _, err := q.Accept(t.Context(), event("delivery-paused")); err != nil {
			t.Fatal(err)
		}
		routeAll(t, q)
		if err := q.Store.SetPaused(t.Context(), "w", "triage", true); err != nil {
			t.Fatal(err)
		}
		if _, err := q.ConsumeOne(t.Context()); err != nil {
			t.Fatal(err)
		}
		receipt, err := q.Receipt(t.Context(), "w", event("delivery-paused").Source, "delivery-paused")
		if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "canceled" || receipt.Routes[0].Failure != "definition_paused" {
			t.Fatalf("receipt = %#v, %v", receipt, err)
		}
	})
	t.Run("disabled subscription cancels the route", func(t *testing.T) {
		q := eventTriggerFixture(t)
		publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened"))
		if _, err := q.Accept(t.Context(), event("delivery-disabled")); err != nil {
			t.Fatal(err)
		}
		routeAll(t, q)
		if err := q.disableDerivedSubscriptionsExcept(t.Context(), "w", "triage", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := q.ConsumeOne(t.Context()); err != nil {
			t.Fatal(err)
		}
		receipt, err := q.Receipt(t.Context(), "w", event("delivery-disabled").Source, "delivery-disabled")
		if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "canceled" || receipt.Routes[0].Failure != "subscription_disabled" {
			t.Fatalf("receipt = %#v, %v", receipt, err)
		}
	})
	t.Run("busy definition with skip policy", func(t *testing.T) {
		q := eventTriggerFixture(t)
		def := eventDefinition("triage", "github.pull_request.opened")
		def.Policy = &automation.Policy{MaxConcurrentRuns: 1, WhenBusy: "skip"}
		publishDefinition(t, q, def)
		if _, err := q.Accept(t.Context(), event("delivery-first")); err != nil {
			t.Fatal(err)
		}
		routeAll(t, q)
		if _, err := q.ConsumeOne(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Accept(t.Context(), event("delivery-second")); err != nil {
			t.Fatal(err)
		}
		routeAll(t, q)
		if _, err := q.ConsumeOne(t.Context()); err != nil {
			t.Fatal(err)
		}
		receipt, err := q.Receipt(t.Context(), "w", event("delivery-second").Source, "delivery-second")
		if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "skipped" || receipt.Routes[0].Failure != "skipped_busy" {
			t.Fatalf("receipt = %#v, %v", receipt, err)
		}
		if runs := runCount(t, q); runs != 1 {
			t.Fatalf("runs = %d, want 1", runs)
		}
	})
}

// TestPostgresEventFlowTriggerView 覆盖 flow-trigger-get 的 event 视图：入口地址由对外地址和
// Connector 入口路径组成，事件类型有序返回，签名密钥不会通过工作区接口返回。
func TestPostgresEventFlowTriggerView(t *testing.T) {
	q := eventTriggerFixture(t)
	publishDefinition(t, q, eventDefinition("triage", "github.pull_request.opened", "github.push"))
	view, err := q.Service.FlowTrigger(t.Context(), flowAdmin(), "w", "triage")
	if err != nil {
		t.Fatal(err)
	}
	if view.Kind != automation.TriggerEvent || view.ConnectorID != "github-com" || len(view.EventTypes) != 2 ||
		view.EventTypes[0] != "github.pull_request.opened" || view.WebhookURL != "https://fusion.example/hooks/connectors/github-com" ||
		view.Secret != "" {
		t.Fatalf("admin view = %#v", view)
	}
	member, err := q.Service.FlowTrigger(t.Context(), principal(iam.WorkspaceMember), "w", "triage")
	if err != nil || member.Secret != "" || member.WebhookURL != view.WebhookURL {
		t.Fatalf("member view = %#v, %v", member, err)
	}
}
