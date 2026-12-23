package agentsservice

import (
	"strconv"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPostgresEditingRunsKeepSavedContentUntilFinalSave(t *testing.T) {
	queue, ingress := flowTriggerFixture(t)
	queue.Service.Lifecycle = queue.Store
	def := definition()
	def.Trigger = &automation.Trigger{Kind: automation.TriggerWebhook}
	current, err := queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, 0)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := queue.Store.LatestRevision(t.Context(), "w", def.ID)
	if err != nil {
		t.Fatal(err)
	}
	partial := incompleteRunEditorDefinition()
	edited, err := queue.Service.SaveFlow(t.Context(), flowAdmin(), partial, current.Revision)
	if err != nil || edited.Paused || edited.PublishedRevision == nil || *edited.PublishedRevision != current.Revision {
		t.Fatalf("active editor save: %#v %v", edited, err)
	}
	run, err := queue.Service.Invoke(t.Context(), flowAdmin(), "w", def.ID, 0, map[string]any{"value": "manual"}, "manual-after-edit")
	assertRunMatchesSavedContent(t, run, err, frozen)
	finishRun(t, queue, run)
	assertWebhookMatchesSavedContent(t, queue, ingress, frozen, "hook-after-edit")
	def.Name = "Finally saved content"
	updated, err := queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, edited.Revision)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := queue.Store.LatestRevision(t.Context(), "w", def.ID)
	if err != nil || latest.Definition.Revision != updated.Revision || latest.Digest == frozen.Digest {
		t.Fatalf("final save did not switch content: %#v %v", latest, err)
	}
	run, err = queue.Service.Invoke(t.Context(), flowAdmin(), "w", def.ID, 0, map[string]any{"value": "manual"}, "manual-after-final")
	assertRunMatchesSavedContent(t, run, err, latest)
	finishRun(t, queue, run)
	assertWebhookMatchesSavedContent(t, queue, ingress, latest, "hook-after-final")
	if _, err = queue.Service.SetPaused(t.Context(), flowAdmin(), "w", def.ID, true); err != nil {
		t.Fatal(err)
	}
	edited, err = queue.Service.SaveFlow(t.Context(), flowAdmin(), partial, updated.Revision)
	if err != nil || !edited.Paused || edited.PublishedRevision == nil || *edited.PublishedRevision != updated.Revision {
		t.Fatalf("editing restored paused flow: %#v %v", edited, err)
	}
	secret := flowSecret(t, queue, "w", def.ID)
	if status := postFlowHook(ingress, "/hooks/cowork/flows/w/"+def.ID, secret, `{"id":"paused-after-edit","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"ignored"}}`); status != 202 {
		t.Fatalf("paused hook: %d", status)
	}
	routeAll(t, queue)
	receipt, err := queue.Receipt(t.Context(), "w", "webhook:w/"+def.ID, "paused-after-edit")
	if err != nil || len(receipt.Routes) != 0 {
		t.Fatalf("editing reactivated paused trigger: %#v %v", receipt, err)
	}
}

func incompleteRunEditorDefinition() automation.Definition {
	def := definition()
	def.Name, def.Activation = "Unfinished content", "event"
	def.Trigger = &automation.Trigger{Kind: automation.TriggerEvent}
	def.State = &automation.StateBinding{From: "half"}
	def.Repositories = []automation.Repository{{URL: "https://"}}
	// 未分配 Agent 是合法编辑中间态；不能借草稿新增任意 Hub 身份。
	def.Graph.WorkNodes[0].AgentRef = nil
	return def
}

func assertRunMatchesSavedContent(t *testing.T, run automation.Run, err error, frozen automation.Revision) {
	t.Helper()
	if err != nil || run.ID == "" || run.Revision != frozen.Definition.Revision || run.Digest != frozen.Digest || run.DefinitionName != frozen.Definition.Name || run.RunAs != frozen.Definition.RunAs {
		t.Fatalf("new run did not freeze saved content: %#v %v; want revision=%d digest=%s", run, err, frozen.Definition.Revision, frozen.Digest)
	}
}

func assertWebhookMatchesSavedContent(t *testing.T, queue *EventQueue, ingress EventIngress, frozen automation.Revision, id string) {
	t.Helper()
	definitionID := frozen.Definition.ID
	secret := flowSecret(t, queue, "w", definitionID)
	body := `{"id":` + strconv.Quote(id) + `,"occurredAt":"2026-10-07T09:00:00Z","data":{"value":"webhook"}}`
	if status := postFlowHook(ingress, "/hooks/cowork/flows/w/"+definitionID, secret, body); status != 202 {
		t.Fatalf("hook: %d", status)
	}
	routeAll(t, queue)
	if _, err := queue.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := queue.Receipt(t.Context(), "w", "webhook:w/"+definitionID, id)
	if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" {
		t.Fatalf("hook admission used unfinished editor input: %#v %v", receipt, err)
	}
	run, err := queue.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	assertRunMatchesSavedContent(t, run, err, frozen)
	finishRun(t, queue, run)
}
