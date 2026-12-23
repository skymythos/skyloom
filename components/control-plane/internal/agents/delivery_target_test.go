package agentsservice

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type fakeGroupChats struct {
	values []string
	users  []string
	err    error
}

func (f fakeGroupChats) EnabledGroupChats(context.Context, string) ([]string, error) {
	return f.values, f.err
}

func (f fakeGroupChats) KnownUserTargets(context.Context, string) ([]string, error) {
	return f.users, f.err
}

// deliverDefinition 返回带结果去向的示例定义。
func deliverDefinition(chat string) automation.Definition {
	def := definition()
	def.DeliverTo = &automation.DeliverTarget{ExternalChatID: chat}
	return def
}

func admissionCode(err error) string {
	if refusal, ok := errors.AsType[*AdmissionError](err); ok {
		return refusal.Code
	}
	return ""
}

// 结果去向必须是本工作区中已启用的群绑定；没有去向时总是通过。
// 停用、私聊和其他工作区的绑定由端口过滤，见 bootstrap 的适配器测试。
func TestValidateDeliverTo(t *testing.T) {
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, GroupChats: fakeGroupChats{values: []string{"ok"}}}
	if err := service.validateDeliverTo(t.Context(), definition()); err != nil {
		t.Fatal("a definition without deliverTo was refused", err)
	}
	if err := service.validateDeliverTo(t.Context(), deliverDefinition("ok")); err != nil {
		t.Fatal(err)
	}
	for _, chat := range []string{"unbound", "OK"} {
		err := service.validateDeliverTo(t.Context(), deliverDefinition(chat))
		if admissionCode(err) != CodeDeliverTargetInvalid || !errors.Is(err, ErrInvalid) {
			t.Fatal(chat, err)
		}
	}
	if err := (&Service{Agents: fixtureHubAgents{}}).validateDeliverTo(t.Context(), deliverDefinition("ok")); admissionCode(err) != CodeDeliverTargetUnavailable {
		t.Fatal("a nil port accepted a delivery target", err)
	}
	failing := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, GroupChats: fakeGroupChats{err: errors.New("down")}}
	if err := failing.validateDeliverTo(t.Context(), deliverDefinition("ok")); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	user := definition()
	user.DeliverTo = &automation.DeliverTarget{ExternalUserID: "ou-known"}
	if err := (&Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, GroupChats: fakeGroupChats{users: []string{"ou-known"}}}).validateDeliverTo(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	user.DeliverTo = &automation.DeliverTarget{ExternalUserID: "ou-other"}
	if admissionCode((&Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, GroupChats: fakeGroupChats{users: []string{"ou-known"}}}).validateDeliverTo(t.Context(), user)) != CodeDeliverTargetInvalid {
		t.Fatal("an unknown user was accepted")
	}
	user.DeliverTo = &automation.DeliverTarget{ExternalChatID: "ok", ExternalUserID: "ou-known"}
	if admissionCode(service.validateDeliverTo(t.Context(), user)) != CodeDeliverTargetInvalid {
		t.Fatal("both ids were accepted")
	}
}

// 发布检查结果去向；发布后的 Run 冻结去向，例行任务和试运行的 Run 不冻结。
func TestPublishedRunFreezesDeliverTo(t *testing.T) {
	store := &memoryStore{}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{}, GroupChats: fakeGroupChats{values: []string{"ok"}},
		Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
			return nil, nil
		}}
	p := principal(iam.WorkspaceMember)
	if _, err := service.Save(t.Context(), p, deliverDefinition("unbound"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), p, "w", "cowork-definition", 1); admissionCode(err) != CodeDeliverTargetInvalid {
		t.Fatal("publish accepted an unbound chat", err)
	}
	if _, err := service.Save(t.Context(), p, deliverDefinition("ok"), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), p, "w", "cowork-definition", 2); err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{"value": "a"}
	run, err := service.Invoke(t.Context(), p, "w", "cowork-definition", 2, inputs, "manual")
	if err != nil || run.DeliverTo == nil || run.DeliverTo.ExternalChatID != "ok" {
		t.Fatal(run, err)
	}
	if run, err = service.Trial(t.Context(), p, "w", "cowork-definition", inputs, "trial"); err != nil || run.DeliverTo != nil {
		t.Fatal("a trial run froze deliverTo", run, err)
	}
}

// 终态事件只在 Run 有去向时带上去向和结论；结论截断到 2KiB，不切断多字节字符。
func TestAddDelivery(t *testing.T) {
	data := map[string]any{"runId": "r"}
	addDelivery(data, automation.Run{Nodes: []automation.NodeResult{{ID: "a", Status: automation.NodeSucceeded, Output: map[string]any{"result": "x"}}}})
	if len(data) != 3 {
		t.Fatal("a run without deliverTo changed the event", data)
	}
	long := strings.Repeat("中", 1000)
	target := &automation.DeliverTarget{ExternalChatID: "ok"}
	addDelivery(data, automation.Run{DeliverTo: target, Failure: "boom", ActiveMillis: 23_000, Nodes: []automation.NodeResult{{ID: "a", Status: automation.NodeSucceeded, Output: map[string]any{"result": long}, Usage: &automation.Usage{CostMicros: 42, CostKnown: true}}}})
	conclusion, _ := data["conclusion"].(string)
	if data["deliverTo"] != target || data["failure"] != "boom" || len(conclusion) > maxConclusionBytes || len(conclusion) < maxConclusionBytes-3 || !utf8.ValidString(conclusion) {
		t.Fatal(len(conclusion), data["deliverTo"])
	}
	if truncateUTF8("short", 10) != "short" {
		t.Fatal("short text changed")
	}
	usage, ok := data["usage"].(*automation.Usage)
	if data["activeMillis"] != int64(23_000) || data["conclusionTruncated"] != true || !ok || usage.CostMicros != 42 || !usage.CostKnown {
		t.Fatalf("completion metrics were not frozen: %#v", data)
	}
}

func TestIdleRunDoesNotRequestDelivery(t *testing.T) {
	run := automation.Run{ID: "idle-run", WorkspaceID: "w", Status: "succeeded",
		DeliverTo: &automation.DeliverTarget{ExternalChatID: "ok"},
		Nodes: []automation.NodeResult{{ID: "execute", Status: automation.NodeSucceeded,
			Output: map[string]any{"result": "本轮无新交付", "notify": false}}}}
	data := map[string]any{}
	addDelivery(data, run)
	if _, exists := data["deliverTo"]; exists {
		t.Fatal("idle completion requested a group message", data)
	}
	if data["conclusion"] != "本轮无新交付" || run.DeliverTo == nil {
		t.Fatal("idle must keep its result and frozen target")
	}
	service := &Service{GroupChats: fakeGroupChats{err: errors.New("must not query delivery targets")}}
	if delivery, err := service.runDelivery(t.Context(), run); err != nil || delivery == nil || delivery.Status != DeliverySkipped || delivery.Attempts != 0 {
		t.Fatalf("silent completion must not appear pending: %#v %v", delivery, err)
	}
	run.Status = "failed"
	addDelivery(data, run)
	if data["deliverTo"] != run.DeliverTo {
		t.Fatal("failure notification was suppressed")
	}
}

func TestProgressSilenceCoversConversationAndNotificationConnections(t *testing.T) {
	run := automation.Run{ID: "silent", WorkspaceID: "w", Status: "succeeded", Origin: testOrigin("chat", "root"), DeliverTo: &automation.DeliverTarget{ExternalChatID: "chat"},
		Nodes: []automation.NodeResult{{ID: "report", Status: "succeeded", Output: map[string]any{"result": "巡检完成", "notify": false}}}}
	for _, status := range []string{"succeeded", "failed", "canceled"} {
		run.Status = status
		data := map[string]any{"notifications": []automation.NotificationSnapshot{{Notification: automation.Notification{ConnectionID: "notify"}}}}
		addDelivery(data, run)
		for _, field := range []string{"origin", "deliverTo", "notifications"} {
			if _, ok := data[field]; ok != (status != "succeeded") {
				t.Fatal(status, field, data)
			}
		}
		if data["conclusion"] != "巡检完成" || run.Origin == nil || run.DeliverTo == nil {
			t.Fatal("silence discarded the report or frozen origin", run, data)
		}
	}
	run.Status = "succeeded"
	delivery, err := (&Service{}).runDelivery(t.Context(), run)
	if err != nil || delivery == nil || delivery.Status != DeliverySkipped {
		t.Fatal("silent origin appeared pending", delivery, err)
	}
}

// 有去向的 Run 的终态事件带 deliverTo 和 conclusion；没有去向时事件数据与改动前相同；
func TestPostgresTerminalEventCarriesDelivery(t *testing.T) {
	store := coworkTestStore(t)
	nodes := []automation.NodeResult{{ID: "a", Status: automation.NodeSucceeded, Output: map[string]any{"result": "final"}, Usage: &automation.Usage{CostMicros: 42, CostKnown: true}}}
	for _, target := range []*automation.DeliverTarget{{ExternalChatID: "ok"}, nil} {
		id := "plain"
		if target != nil {
			id = "delivered"
		}
		run := automation.Run{ID: id, WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "running", Digest: "d", DeliverTo: target}
		if _, err := store.CreateRun(t.Context(), run, id, "request"); err != nil {
			t.Fatal(err)
		}
		run.Status, run.Nodes, run.UpdatedAt, run.ActiveMillis = "succeeded", nodes, time.Now().UTC(), 23_000
		if err := store.UpdateRun(t.Context(), run, "running", 1); err != nil {
			t.Fatal(err)
		}
		var chat, conclusion *string
		var duration, cost *int64
		var costKnown *bool
		var keys int
		if err := store.Pool.QueryRow(t.Context(), `SELECT body->'data'->'deliverTo'->>'externalChatId',body->'data'->>'conclusion',(SELECT count(*) FROM jsonb_object_keys(body->'data')),(body#>>'{data,activeMillis}')::bigint,(body#>>'{data,usage,costMicros}')::bigint,(body#>>'{data,usage,costKnown}')::boolean FROM cowork_events WHERE workspace_id='w' AND body->>'type'='cowork.run.succeeded' AND body->'data'->>'runId'=$1`, id).Scan(&chat, &conclusion, &keys, &duration, &cost, &costKnown); err != nil {
			t.Fatal(err)
		}
		if target == nil && (chat != nil || conclusion == nil || *conclusion != "final" || keys != 11) {
			t.Fatal("a run without deliverTo changed the terminal event", keys)
		}
		if target != nil && (chat == nil || *chat != "ok" || conclusion == nil || *conclusion != "final") {
			t.Fatal(chat, conclusion)
		}
		if target != nil && (duration == nil || *duration != 23_000 || cost == nil || *cost != 42 || costKnown == nil || !*costKnown) {
			t.Fatal("terminal event lost recorded notification statistics", duration, cost, costKnown)
		}
		stored, err := store.GetRun(t.Context(), "w", id)
		if err != nil || stored.Status != "succeeded" || len(stored.Nodes) != 1 || stored.Nodes[0].Output["result"] != "final" {
			t.Fatal(stored, err)
		}
	}
}
