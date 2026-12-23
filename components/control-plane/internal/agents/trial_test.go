package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func (s *memoryStore) SaveTrialRevision(_ context.Context, r automation.Revision) error {
	s.revision = r
	return nil
}
func (s *memoryStore) GetTrialRevision(context.Context, string, string, string) (automation.Revision, error) {
	return s.revision, nil
}

// 成员可以试运行引用本工作区可用环境的草稿，也可以试运行不引用环境的草稿。
func TestMemberTrialsFlowWithEnvironments(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	inputs := map[string]any{"value": "a"}
	run, err := service.Trial(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, inputs, "k")
	if err != nil || !run.Trial || run.Trigger == nil || run.Trigger.Kind != TriggerTrial || len(run.Environments) != 2 {
		t.Fatal(run, err)
	}
	plain, _ := environmentService(t, publishedDefinition(), nil, &fakeWorker{})
	if run, err = plain.Trial(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", inputs, "k"); err != nil || !run.Trial {
		t.Fatal(run, err)
	}
}

// Trial 先拒绝无权限、无效键和缺少 Worker 的请求，再读取草稿。
func TestTrialRefusesBeforeReadingTheDraft(t *testing.T) {
	service, _ := environmentService(t, publishedDefinition(), nil, &fakeWorker{})
	viewer := principal(iam.WorkspaceViewer)
	if _, err := service.Trial(t.Context(), viewer, "w", "cowork-definition", nil, "k"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.Trial(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", nil, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	service.Workers = nil
	if _, err := service.Trial(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", nil, "k"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	service.Workers = &fakeWorker{}
	if _, err := service.Trial(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", map[string]any{"value": 123}, "k"); !errors.Is(err, ErrInvalid) {
		t.Fatal("incorrect input type accepted", err)
	}
}

// publishedDefinition 返回 revision 为 1 的示例定义，Freeze 需要非零 revision。
func publishedDefinition() automation.Definition {
	def := definition()
	def.Revision = 1
	return def
}

func TestTrialAcceptsPartialPromptInputs(t *testing.T) {
	def := publishedDefinition()
	def.Graph.WorkNodes[0].Inputs = []automation.Field{{Name: "value", Type: "string", Required: true, Source: "task:value"}, {Name: "missing", Type: "string", Required: true, Source: "task:missing"}}
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	for key, inputs := range map[string]map[string]any{"empty": nil, "partial": {"value": "known"}} {
		run, err := service.Trial(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, inputs, "partial-prompt-"+key)
		if err != nil || !run.Trial {
			t.Fatal(run, err)
		}
		if _, exists := run.Inputs["missing"]; exists || len(run.Inputs) != len(inputs) {
			t.Fatal("missing parameter was filled during admission")
		}
	}
}

// 未发布的草稿可以试运行；同一个键只创建一次；试运行不占用已发布的版本号；
// 同一编排有 running 的 Run 时，试运行仍立即开始；结束后没有投递，也不触发订阅。
func TestPostgresTrialRunsTheCurrentDraft(t *testing.T) {
	q := eventQueueFixture(t)
	store := q.Store
	ctx := t.Context()
	busy := automation.Run{ID: "busy", WorkspaceID: "w", DefinitionID: "first", Revision: 1, CreatedBy: "member", RunAs: "member", Status: "running", Inputs: map[string]any{}}
	if _, err := store.CreateRun(ctx, busy, "busy", "busy"); err != nil {
		t.Fatal(err)
	}
	draft := definition()
	draft.ID, draft.Name, draft.Revision = "first", "Changed draft", 2
	if _, err := store.SaveDefinition(ctx, draft, 1); err != nil {
		t.Fatal(err)
	}
	member := principal(iam.WorkspaceMember)
	inputs := map[string]any{"value": "a"}
	run, err := q.Service.Trial(ctx, member, "w", "first", inputs, "trial-1")
	if err != nil || !run.Trial || run.Status != "queued" || run.Revision != 2 || run.DefinitionName != "Changed draft" {
		t.Fatal(run, err)
	}
	again, err := q.Service.Trial(ctx, member, "w", "first", inputs, "trial-1")
	if err != nil || again.ID != run.ID {
		t.Fatal("the same key created a second trial run", again, err)
	}
	if latest, err := store.LatestRevision(ctx, "w", "first"); err != nil || latest.Definition.Revision != 1 {
		t.Fatal("trial took a published revision", latest, err)
	}
	fresh := definition()
	fresh.ID, fresh.Revision = "fresh", 1
	if _, err = store.SaveDefinition(ctx, fresh, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Service.Trial(ctx, member, "w", "fresh", inputs, "trial-2"); err != nil {
		t.Fatal("an unpublished draft could not trial-run", err)
	}
	finishTrial(t, q, run)
}

// finishTrial 让试运行成功结束，并确认结束事件不投递、不触发订阅。
func finishTrial(t *testing.T, q *EventQueue, run automation.Run) {
	t.Helper()
	ctx := t.Context()
	run.Notifications = []automation.NotificationSnapshot{installNotificationConnection(t, q, nil)}
	if _, err := q.SaveSubscription(ctx, principal(iam.WorkspaceMember), automation.Subscription{ID: "chain", WorkspaceID: "w", Enabled: true, Source: "cowork", Type: "cowork.run.succeeded", DefinitionID: "second", Revision: 1, Mapping: map[string]string{"value": "runId"}}, 0); err != nil {
		t.Fatal(err)
	}
	observed := run
	observed.Status = "succeeded"
	q.Service.Workers = &fakeWorker{result: observed}
	if err := q.Service.reconcile(ctx, run); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	var trialEvents, completed, deliveries, routes int
	err := q.Store.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE body->>'type'='cowork.run.succeeded' AND body->'data'->>'trial'='true'),count(*) FILTER (WHERE body->>'type'='cowork.run.completed') FROM cowork_events WHERE workspace_id='w'`).Scan(&trialEvents, &completed)
	if err != nil || trialEvents != 1 || completed != 0 {
		t.Fatal(trialEvents, completed, err)
	}
	if err = q.Store.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM cowork_event_deliveries),(SELECT count(*) FROM cowork_event_routes)`).Scan(&deliveries, &routes); err != nil || deliveries != 0 || routes != 0 {
		t.Fatal("a trial event was delivered or routed", deliveries, routes, err)
	}
}

// 存量草稿携带审批字段时，试运行也不会创建审批项。
func TestPostgresTrialDoesNotCreateApproval(t *testing.T) {
	h := newWaitHarness(t)
	draft := gatedDefinition()
	draft.Revision = 2
	draft.Graph.WorkNodes[1].Approval = &automation.Approval{When: "start", Approvers: []string{"draft-approver"}}
	if _, err := h.store.SaveDefinition(t.Context(), draft, 1); err != nil {
		t.Fatal(err)
	}
	run, err := h.service.Trial(t.Context(), creator(), "w", draft.ID, map[string]any{"value": "a"}, "trial-wait")
	if err != nil || !run.Trial || run.Revision != 2 {
		t.Fatal(run, err)
	}
	h.runID = run.ID
	h.observe("waiting", node("A", "succeeded"), node("B", "waiting"))
	if len(h.waits()) != 0 || len(h.commands()) != 1 {
		t.Fatal("trial recreated approval")
	}
}
