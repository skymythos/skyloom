package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"sync"
	"time"
)

// 两个受监督 worker 消费持久输入；关闭时取消并等待，进程重启由租约接管。
func (a *roleAutoRuntime) startMaterialWorkers(ctx context.Context) func() {
	if a.reports == nil {
		return func() {}
	}
	run, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { a.reports.materialWorker(run) })
	}
	return func() { cancel(); wg.Wait() }
}

func (r *workReports) materialWorker(ctx context.Context) {
	backoff := pollbackoff.NewIdle(time.Second)
	passes := 0
	for {
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
		call, cancel := context.WithTimeout(ctx, 5*time.Minute)
		worked, _ := r.processMaterialQueuePass(call)
		cancel()
		if worked {
			backoff.Reset()
		}
		passes++
		if passes%60 == 0 {
			cleanup, stop := context.WithTimeout(ctx, 15*time.Second)
			_ = r.materials.Cleanup(cleanup)
			stop()
		}
	}
}

func (r *workReports) processMaterialQueue(ctx context.Context) error {
	_, err := r.processMaterialQueuePass(ctx)
	return err
}

func (r *workReports) processMaterialQueuePass(ctx context.Context) (bool, error) {
	id, err := r.materials.NextQueued(ctx)
	if err != nil || id == "" {
		return false, err
	}
	root, j, p, err := r.materialJob(ctx, id)
	if err != nil {
		return true, err
	}
	service := *r.materials
	service.SourceCheck = func(ctx context.Context, a gc.Attachment) (string, error) { return r.materialSource(ctx, j, a) }
	input, err := r.queuedMaterialInput(iam.WithPrincipal(ctx, p), service, id, j)
	if err != nil {
		return true, err
	}
	return true, r.materialJobFinished(ctx, root, p, input)
}
func (r *workReports) materialJob(ctx context.Context, id string) (collaborationrun.Root, groups.Invocation, iam.Principal, error) {
	var rootID, invocation string
	err := r.store.Pool.QueryRow(ctx, `SELECT root_id,invocation_id FROM fusion_work_intakes WHERE material_input_id=$1 AND phase='processing'`, id).Scan(&rootID, &invocation)
	if err != nil {
		return collaborationrun.Root{}, groups.Invocation{}, iam.Principal{}, err
	}
	j, err := r.intakeInvocation(ctx, invocation)
	if err != nil {
		return collaborationrun.Root{}, j, iam.Principal{}, err
	}
	p, err := r.sourceAuthority(ctx, j)
	if err != nil {
		return collaborationrun.Root{}, j, p, err
	}
	root, err := r.auto.repo.GetRoot(ctx, rootID)
	if err != nil {
		return root, j, p, err
	}
	if root.OwnerUserID != p.SubjectID || root.State != collaborationrun.RootActive {
		return root, j, p, nativereport.ErrForbidden
	}
	return root, j, p, nil
}
func (r *workReports) materialJobFinished(ctx context.Context, root collaborationrun.Root, p iam.Principal, input gc.MaterialInput) error {
	summary := input.Summary()
	summary.State = "ready"
	phase := "ready"
	if summary.Failed > 0 || summary.Partial > 0 {
		summary.State = "waiting_input"
		phase = "waiting_input"
	}
	scope, err := r.scope(ctx, p, root)
	if err != nil {
		return err
	}
	if err = r.store.BindMaterials(ctx, scope, &summary); err != nil {
		return err
	}
	_, err = r.store.Pool.Exec(ctx, `UPDATE fusion_work_intakes SET phase=$2,updated_at=now() WHERE material_input_id=$1 AND phase='processing'`, input.ID, phase)
	if err == nil {
		_ = r.projectCard(iam.WithPrincipal(ctx, p), p, root)
	}
	return err
}

func (r *workReports) checkIntakeMaterials(ctx context.Context, execution string) error {
	var id string
	if err := r.store.Pool.QueryRow(ctx, `SELECT material_input_id FROM fusion_work_intakes WHERE execution_id=$1`, execution).Scan(&id); err != nil {
		return err
	}
	err := r.checkInputSources(ctx, id)
	if err != nil {
		return r.invalidateIntake(ctx, execution, id, err)
	}
	return nil
}

func (r *workReports) checkInputSources(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	v, err := r.materials.Input(ctx, id)
	if err != nil {
		return err
	}
	var invocation string
	if err = r.store.Pool.QueryRow(ctx, `SELECT invocation_id FROM fusion_work_intakes WHERE execution_id=(SELECT execution_id FROM fusion_group_material_inputs WHERE id=$1)`, id).Scan(&invocation); err != nil {
		var execution string
		if e := r.store.Pool.QueryRow(ctx, `SELECT execution_id FROM fusion_group_material_inputs WHERE id=$1`, id).Scan(&execution); e != nil {
			return e
		}
		_, invocation, err = r.source(ctx, execution)
		if err != nil {
			return err
		}
	}
	j, err := r.intakeInvocation(ctx, invocation)
	if err != nil {
		return err
	}
	for _, m := range v.Materials {
		if m.State == "failed" {
			continue
		}
		if _, err = r.materialSource(ctx, j, m.Attachment); err != nil {
			return &groupmaterials.SourceFailure{ID: m.ID, Cause: err}
		}
	}
	return nil
}

// 解析结果已确认而 Work 投影尚未提交时，恢复沿用已确认输入，不能丢在 processing。
func (r *workReports) queuedMaterialInput(ctx context.Context, s groupmaterials.Service, id string, j groups.Invocation) (gc.MaterialInput, error) {
	var state string
	if err := s.Pool.QueryRow(ctx, `SELECT state FROM fusion_group_material_inputs WHERE id=$1`, id).Scan(&state); err != nil {
		return gc.MaterialInput{}, err
	}
	if state == "ready" {
		return s.Input(ctx, id)
	}
	return s.ProcessQueued(ctx, id, func(ctx context.Context, a gc.Attachment) ([]byte, error) { return r.fetchMaterial(ctx, j, a) })
}
