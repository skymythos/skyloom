package flowschedule

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

// fakeFlowSchedules 是可变的定时编排列表。
type fakeFlowSchedules struct {
	list []agentsservice.FlowSchedule
	err  error
}

func (f *fakeFlowSchedules) ListFlowSchedules(context.Context) ([]agentsservice.FlowSchedule, error) {
	return f.list, f.err
}

func reportSchedule() agentsservice.FlowSchedule {
	return agentsservice.FlowSchedule{WorkspaceID: "w", DefinitionID: "report", Revision: 2, Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}
}

func newFlowReconciler(t *testing.T, flows FlowSchedules, applier Applier) *Reconciler {
	t.Helper()
	reconciler, err := NewReconciler(ReconcilerConfig{Applier: applier, Namespace: "fusion",
		IngressBaseURL: "http://fusion-control-plane.fusion.svc", RootSecret: strings.Repeat("r", 32), FlowSchedules: flows,
		ProducerImage: "registry.example.com/fusion/control-plane@sha256:" + strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal(err)
	}
	return reconciler
}

// cronJobOf 返回一组对象中的 CronJob 和它的 dispatch 环境变量。
func cronJobOf(t *testing.T, objects []map[string]any) (map[string]any, map[string]any) {
	t.Helper()
	cron := objects[len(objects)-1]
	if cron["kind"] != "CronJob" {
		t.Fatalf("last object = %#v", cron)
	}
	spec := cron["spec"].(map[string]any)
	pod := spec["jobTemplate"].(map[string]any)["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	env := map[string]any{}
	for _, item := range pod["containers"].([]any)[0].(map[string]any)["env"].([]any) {
		entry := item.(map[string]any)
		env[entry["name"].(string)] = entry["value"]
	}
	return cron, env
}

func TestFlowTargetRendersScheduleTimezoneSuspendAndPath(t *testing.T) {
	schedule := reportSchedule()
	schedule.Paused = true
	request := goldenRequest()
	request.Target = FlowTarget(schedule)
	objects, err := Render(request)
	if err != nil {
		t.Fatal(err)
	}
	cron, env := cronJobOf(t, objects)
	spec := cron["spec"].(map[string]any)
	if spec["schedule"] != "0 9 * * *" || spec["timeZone"] != "Asia/Shanghai" || spec["suspend"] != true {
		t.Fatalf("spec = %#v", spec)
	}
	name := cron["metadata"].(map[string]any)["name"].(string)
	if !strings.HasPrefix(name, "fusion-flow-") || name != FlowTargetID("w", "report") || len(name) > 52 {
		t.Fatalf("name = %q", name)
	}
	if env["EVENT_URL"] != "http://fusion-control-plane.fusion.svc/hooks/cowork/flow-schedules/w/report" || env["SCHEDULE_GENERATION"] != "2" || env["SCHEDULE_ID"] != name {
		t.Fatalf("env = %#v", env)
	}
	var data map[string]any
	if err = json.Unmarshal([]byte(env["EVENT_DATA"].(string)), &data); err != nil || data["workspaceId"] != "w" || data["definitionId"] != "report" {
		t.Fatalf("data = %#v, %v", data, err)
	}
	schedule.Timezone = ""
	if target := FlowTarget(schedule); target.Timezone != "UTC" {
		t.Fatalf("empty timezone = %q", target.Timezone)
	}
}

// 定义 ID 只在工作区内唯一，所以名称绑定工作区；名称不带代次，改版时原地更新。
func TestFlowTargetIDIsScopedToTheWorkspaceAndStableAcrossRevisions(t *testing.T) {
	if FlowTargetID("w", "report") == FlowTargetID("w2", "report") {
		t.Fatal("two workspaces share one CronJob name")
	}
	first := FlowTarget(reportSchedule())
	revised := reportSchedule()
	revised.Revision++
	if second := FlowTarget(revised); second.ID != first.ID || second.Generation == first.Generation {
		t.Fatalf("the target id changed with the revision: %#v vs %#v", first, second)
	}
}

func TestReconcileFlowsCreatesRevisesPausesAndDeletes(t *testing.T) {
	flows := &fakeFlowSchedules{list: []agentsservice.FlowSchedule{reportSchedule()}}
	applier := &fakeApplier{}
	reconciler := newFlowReconciler(t, flows, applier)
	id := FlowTargetID("w", "report")

	// 新增：应用 6 个对象；状态不变时下一次不再应用。
	if err := reconciler.ReconcileFlows(t.Context()); err != nil || len(applier.applied) != 1 || len(applier.applied[0]) != 6 {
		t.Fatalf("create applied=%d err=%v", len(applier.applied), err)
	}
	if err := reconciler.ReconcileFlows(t.Context()); err != nil || len(applier.applied) != 1 {
		t.Fatalf("a settled flow was applied again: %d, %v", len(applier.applied), err)
	}

	// 改版：同名对象带新的 cron 和代次，不删除任何对象。
	flows.list[0].Revision, flows.list[0].Cron = 3, "30 8 * * 1-5"
	if err := reconciler.ReconcileFlows(t.Context()); err != nil || len(applier.applied) != 2 {
		t.Fatalf("revise applied=%d err=%v", len(applier.applied), err)
	}
	cron, env := cronJobOf(t, applier.applied[1])
	if cron["metadata"].(map[string]any)["name"] != id || cron["spec"].(map[string]any)["schedule"] != "30 8 * * 1-5" || env["SCHEDULE_GENERATION"] != "3" || len(applier.removed) != 0 {
		t.Fatalf("revised cron = %#v, env = %#v, removed = %#v", cron, env, applier.removed)
	}

	// 暂停：CronJob 保留但暂停。
	flows.list[0].Paused = true
	if err := reconciler.ReconcileFlows(t.Context()); err != nil || len(applier.applied) != 3 {
		t.Fatalf("pause applied=%d err=%v", len(applier.applied), err)
	}
	if cron, _ = cronJobOf(t, applier.applied[2]); cron["spec"].(map[string]any)["suspend"] != true {
		t.Fatalf("paused cron = %#v", cron)
	}

	// 删除：编排不再列出，回收删除它的对象。
	flows.list = nil
	applier.clusterD = []string{id}
	if err := reconciler.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(applier.removed) != 1 || applier.removed[0] != id {
		t.Fatalf("removed = %#v", applier.removed)
	}
}

// 应用失败时不记为已应用，下一次重试；一个编排失败不阻止其它编排。
func TestReconcileFlowsRetriesAFailedApply(t *testing.T) {
	broken := reportSchedule()
	broken.DefinitionID, broken.Cron = "broken", "0 9 * * MON"
	flows := &fakeFlowSchedules{list: []agentsservice.FlowSchedule{broken, reportSchedule()}}
	applier := &fakeApplier{failWith: errors.New("apiserver unavailable")}
	reconciler := newFlowReconciler(t, flows, applier)
	if err := reconciler.ReconcileFlows(t.Context()); err == nil {
		t.Fatal("a failed apply was not reported")
	}
	applier.failWith = nil
	err := reconciler.ReconcileFlows(t.Context())
	if !errors.Is(err, ErrInvalid) || len(applier.applied) != 1 {
		t.Fatalf("retry applied=%d err=%v", len(applier.applied), err)
	}
	flows.err = errors.New("database unavailable")
	if err = reconciler.ReconcileFlows(t.Context()); !errors.Is(err, flows.err) {
		t.Fatalf("list error = %v", err)
	}
}

// 回收时列表读取失败，不删除任何对象。
func TestCollectStopsWhenFlowSchedulesFail(t *testing.T) {
	flows := &fakeFlowSchedules{err: errors.New("database unavailable")}
	applier := &fakeApplier{clusterD: []string{FlowTargetID("w", "report")}}
	reconciler := newFlowReconciler(t, flows, applier)
	if err := reconciler.Collect(t.Context()); !errors.Is(err, flows.err) || len(applier.removed) != 0 {
		t.Fatalf("removed=%#v err=%v", applier.removed, err)
	}
}
