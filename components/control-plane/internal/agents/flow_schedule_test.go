package agentsservice

import (
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// publishSchedule 保存并发布一个定时编排。参数不是必填，因为定时事件不带参数。
func publishSchedule(t *testing.T, q *EventQueue, id string) automation.Revision {
	t.Helper()
	def := definition()
	def.ID, def.Trigger = id, &automation.Trigger{Kind: automation.TriggerSchedule, Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}
	def.Graph.WorkNodes[0].Inputs[0].Required = false
	saved, err := q.Service.Save(t.Context(), flowAdmin(), def, 0)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := q.Service.Publish(t.Context(), flowAdmin(), "w", id, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestPostgresFlowScheduleIngressIsNotDeprecated(t *testing.T) {
	q, h := flowTriggerFixture(t)
	publishSchedule(t, q, "nightly")
	secret, err := FlowScheduleSecret(flowRoot, "w", "nightly")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"id":"2:2026-10-07T02:00:00Z","occurredAt":"2026-10-07T02:00:00Z","data":{"scheduledAt":"2026-10-07T02:00:00Z"}}`
	w := postFlowHookRecorder(h, FlowScheduleIngressPath("w", "nightly"), secret, body)
	if w.Code != 202 {
		t.Fatalf("signed schedule event = %d", w.Code)
	}
	if w.Header().Get("Deprecation") != "" || w.Header().Get("Link") != "" {
		t.Fatalf("schedule headers = %v", w.Header())
	}
}

func TestPostgresFlowScheduleIngressCreatesARun(t *testing.T) {
	q, h := flowTriggerFixture(t)
	publishSchedule(t, q, "nightly")
	secret, err := FlowScheduleSecret(flowRoot, "w", "nightly")
	if err != nil {
		t.Fatal(err)
	}
	webhook, err := flowWebhookSecret(flowRoot, "w", "nightly")
	if err != nil || webhook == secret {
		t.Fatalf("the schedule secret equals the webhook secret: %v", err)
	}
	body := `{"id":"2:2026-10-07T01:00:00Z","occurredAt":"2026-10-07T01:00:00Z","data":{"scheduledAt":"2026-10-07T01:00:00Z"}}`
	if code := postFlowHook(h, "/hooks/cowork/flows/w/nightly", webhook, body); code != 401 {
		t.Fatalf("webhook path of a schedule = %d", code)
	}
	if code := postFlowHook(h, FlowScheduleIngressPath("w", "nightly"), webhook, body); code != 401 {
		t.Fatalf("webhook secret on the schedule path = %d", code)
	}
	if code := postFlowHook(h, FlowScheduleIngressPath("w", "nightly"), secret, body); code != 202 {
		t.Fatalf("signed schedule event = %d", code)
	}
	routeAll(t, q)
	if _, err = q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := q.Receipt(t.Context(), "w", "flow-schedule:w/nightly", "2:2026-10-07T01:00:00Z")
	if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	run, err := q.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if err != nil || run.Trigger.Kind != "event" || run.CreatedBy != "member" {
		t.Fatalf("run = %#v, %v", run, err)
	}
}

func TestPostgresListFlowSchedulesFollowsPublicationPauseAndDeletion(t *testing.T) {
	q, _ := flowTriggerFixture(t)
	store := q.Store
	revision := publishSchedule(t, q, "nightly")
	publishTrigger(t, q, "w", "hook", automation.TriggerWebhook)
	want := FlowSchedule{WorkspaceID: "w", DefinitionID: "nightly", Revision: revision.Definition.Revision, Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}
	schedules, err := store.ListFlowSchedules(t.Context())
	if err != nil || len(schedules) != 1 || schedules[0] != want {
		t.Fatalf("schedules = %#v, %v", schedules, err)
	}
	if err = store.SetPaused(t.Context(), "w", "nightly", true); err != nil {
		t.Fatal(err)
	}
	want.Paused = true
	if schedules, err = store.ListFlowSchedules(t.Context()); err != nil || len(schedules) != 1 || schedules[0] != want {
		t.Fatalf("paused schedules = %#v, %v", schedules, err)
	}
	if err = store.DeleteFlow(t.Context(), "w", "nightly"); err != nil {
		t.Fatal(err)
	}
	if schedules, err = store.ListFlowSchedules(t.Context()); err != nil || len(schedules) != 0 {
		t.Fatalf("deleted schedules = %#v, %v", schedules, err)
	}
}

func TestParseFlowIngressPathRejectsForeignShapes(t *testing.T) {
	for _, path := range []string{"flow-schedules/w", "flow-schedules/w/a/b", "flow-schedules//a", "routines/acr-1", "flows/w"} {
		if _, _, _, ok := parseFlowIngressPath(path); ok {
			t.Fatalf("%q was parsed", path)
		}
	}
	entry, workspace, id, ok := parseFlowIngressPath("flow-schedules/w/a")
	if !ok || entry != scheduleEntry || workspace != "w" || id != "a" {
		t.Fatalf("parsed = %#v %q %q %v", entry, workspace, id, ok)
	}
}
