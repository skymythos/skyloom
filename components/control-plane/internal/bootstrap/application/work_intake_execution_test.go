package application

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func intakeDocument() []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("word/document.xml")
	_, _ = w.Write([]byte("<document><p><t>Plan A costs 1200 USD</t></p></document>"))
	_ = z.Close()
	return b.Bytes()
}

func TestIntakeExecuteDisplaysBeforeRunnerAndResumesSameWork(t *testing.T) {
	t.Parallel()
	f, j, q, _ := newPendingMaterialWork(t)
	r := f.reports
	var steps []string
	c := &materialChat{executionChatFixture: &executionChatFixture{steps: &steps, detail: chat.ConversationDetail{Conversation: chat.Conversation{ID: q.ConversationID, Type: chat.ConversationTypeAgentSession}}}}
	e := &executionEmployeeFixture{}
	x := groupChatExecution{reports: func() *workReports { return r }, materials: r.materials, groups: executionGroupProbe{r.groups, &steps}, employees: e, chat: c, runner: executionRunnerFixture{steps: &steps}, targets: &executionTargetFixture{target: collaboration.ExecutionTarget{OwnerID: f.owner.SubjectID, EnvironmentID: "sandbox", Generation: 3}}, receipts: postgresGroupExecutions{pool: r.store.Pool, bodies: r.bodies}}
	ctx := context.WithValue(t.Context(), materialFetcherKey{}, groupmaterials.Fetch(func(context.Context, gc.Attachment) ([]byte, error) {
		t.Fatal("invocation performed parsing")
		return nil, nil
	}))
	e.onGet = func(int) (employee.View, error) {
		return employee.View{Instance: employee.Instance{Lifecycle: employee.Active}, Readiness: employee.Readiness{State: "offline"}}, nil
	}
	if _, err := x.Execute(ctx, f.owner, j.ID, q); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(t.Context(), collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil || len(steps) != 0 || len(c.submitted) != 0 {
		t.Fatal("not visible before runner", root, steps, err)
	}
	if _, err = x.Execute(ctx, f.owner, j.ID, q); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal("duplicate admission", err)
	}
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-file", nil
	}
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) { return intakeDocument(), nil }
	if err = r.processMaterialQueue(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 环境仍未就绪时保留已受理 Work，不消耗模型 Turn。
	if _, err = x.Execute(ctx, f.owner, j.ID, q); !errors.Is(err, groups.ErrWaitingContext) || len(steps) != 0 {
		t.Fatal("offline runner was used", steps, err)
	}
	e.onGet = nil
	v, err := x.Execute(ctx, f.owner, j.ID, q)
	if err != nil || v.(groupExecutionResult).TurnID != "actual-turn" {
		t.Fatal(v, err)
	}
	if !reflect.DeepEqual(steps, []string{"apply", "ack", "admit", "submit"}) || len(c.uploads) != 1 || c.owner != f.owner.SubjectID || !strings.Contains(c.submitted[0].Text, "1200 USD") {
		t.Fatal("owner import/barrier lost", steps, c)
	}
	work, err := r.store.GetWork(t.Context(), root.ID)
	if err != nil || work.ID != root.ID || work.RequirementRevision != 1 || work.Materials.Revision != 1 || work.Phase != "submitted" {
		t.Fatal(work, err)
	}
}

func TestIntakeExecuteRevokedEmployeeNeverCreatesWork(t *testing.T) {
	t.Parallel()
	f, j, q, _ := newPendingMaterialWork(t)
	r := f.reports
	var steps []string
	e := &executionEmployeeFixture{onGet: func(int) (employee.View, error) { return employee.View{}, groups.ErrForbidden }}
	x := groupChatExecution{reports: func() *workReports { return r }, groups: r.groups, employees: e, chat: &executionChatFixture{steps: &steps}, runner: executionRunnerFixture{steps: &steps}, targets: &executionTargetFixture{}, receipts: postgresGroupExecutions{pool: r.store.Pool, bodies: r.bodies}}
	ctx := context.WithValue(t.Context(), materialFetcherKey{}, groupmaterials.Fetch(nil))
	if _, err := x.Execute(ctx, f.owner, j.ID, q); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	var count int
	if err := r.store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_work_intakes`).Scan(&count); err != nil || count != 0 {
		t.Fatal("revoked employee created work", count, err)
	}
	e.onGet = func(int) (employee.View, error) { return employee.View{}, nil }
	if _, err := x.Execute(ctx, f.owner, j.ID, q); !errors.Is(err, employee.ErrNotReady) {
		t.Fatal(err)
	}
}

func TestMaterialWorkerRecoversCompletedParseBeforeProjection(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	if err := r.openIntake(t.Context(), f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	var input string
	if err := r.store.Pool.QueryRow(t.Context(), `SELECT material_input_id FROM fusion_work_intakes WHERE execution_id=$1`, execution).Scan(&input); err != nil {
		t.Fatal(err)
	}
	service := *r.materials
	service.SourceCheck = func(context.Context, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-file", nil
	}
	if _, err := service.ProcessQueued(t.Context(), input, func(context.Context, gc.Attachment) ([]byte, error) { return intakeDocument(), nil }); err != nil {
		t.Fatal(err)
	}
	// 模拟结果已持久化后进程中断：恢复只投影，不能下载或重新解析。
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) {
		t.Error("completed input downloaded again")
		return nil, groups.ErrForbidden
	}
	r.auto.reports = r
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	stop := r.auto.startMaterialWorkers(ctx)
	<-ctx.Done()
	stop()
	phase, err := r.intakePhase(t.Context(), execution)
	if err != nil || phase != "ready" {
		t.Fatal("durable parse stranded", phase, err)
	}
	if id, err := r.materials.NextQueued(t.Context()); err != nil || id != "" {
		t.Fatal("finished input requeued", id, err)
	}
}
