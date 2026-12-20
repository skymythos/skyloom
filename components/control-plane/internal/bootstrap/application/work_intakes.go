package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// prepareIntake 在 Runner 和解析器之前建立真实 Work；后续调用只查询持久处理结果。
// 没有受验真 IM invocation 的 HTTP 入口继续原屏障，不能伪造早期群任务。
func (x groupChatExecution) prepareIntake(ctx context.Context, p iam.Principal, key, execution string, q grouphttp.ExecuteRequest, message gc.Event) error {
	if !x.hasIntakeContext(ctx) {
		return nil
	}
	r := x.reports()
	j, err := r.intakeInvocation(ctx, key)
	if err != nil {
		return err
	}
	if !intakeRequestMatches(j, p, q) {
		return groups.ErrForbidden
	}
	phase, err := r.intakePhase(ctx, execution)
	if err != nil {
		return err
	}
	if phase == "" || phase == "collecting" {
		return r.openIntake(ctx, p, j, execution, q, message)
	}
	if phase != "ready" && phase != "submitted" {
		return groups.ErrWaitingContext
	}
	return r.checkIntakeMaterials(ctx, execution)
}
func (x groupChatExecution) hasIntakeContext(ctx context.Context) bool {
	return x.reports != nil && x.reports() != nil && ctx.Value(materialFetcherKey{}) != nil
}
func (r *workReports) intakePhase(ctx context.Context, id string) (string, error) {
	var phase string
	err := r.store.Pool.QueryRow(ctx, `SELECT phase FROM fusion_work_intakes WHERE execution_id=$1`, id).Scan(&phase)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return phase, err
}

func (r *workReports) openIntake(ctx context.Context, p iam.Principal, j groups.Invocation, execution string, q grouphttp.ExecuteRequest, message gc.Event) error {
	snap, err := r.groups.Context(ctx, p, groups.ReadRequest{GroupChatID: q.GroupChatID, TopicID: q.TopicID, CutoffSeq: &q.CutoffSeq})
	if err != nil {
		return err
	}
	if snap.SnapshotID != q.SnapshotID {
		return groups.ErrConflict
	}
	scope, err := r.registerIntake(ctx, p, j, execution, q, snap)
	if err != nil {
		return err
	}
	root, err := r.openIntakeRoot(ctx, p, j, q)
	if err != nil {
		return err
	}
	scope.RootID, scope.RequirementRevision = root.ID, root.RequirementRevision
	_, err = r.store.Pool.Exec(ctx, `UPDATE fusion_work_intakes SET root_id=$2 WHERE execution_id=$1 AND (root_id='' OR root_id=$2)`, execution, root.ID)
	if err != nil {
		return err
	}
	if err = r.store.Title(ctx, root.ID, publicIntakeTitle(message.Text)); err != nil {
		return err
	}
	summary, err := r.materials.Enqueue(ctx, groupmaterials.Scope{ExecutionID: execution, OwnerID: p.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID}, replyMaterials(snap, message.ReplyTo), "")
	if errors.Is(err, groupmaterials.ErrLimit) {
		return r.intakeLimit(ctx, p, root, execution)
	}
	if err != nil {
		return err
	}
	if err = r.enqueueIntakeVersion(ctx, execution, scope, &summary); err != nil {
		return err
	}
	_ = r.projectCard(ctx, p, root)
	return groups.ErrWaitingContext
}
func (r *workReports) registerIntake(ctx context.Context, p iam.Principal, j groups.Invocation, execution string, q grouphttp.ExecuteRequest, snap gc.Snapshot) (nativereport.Scope, error) {
	domain, err := r.sourceAPIDomain(ctx, j.Source)
	if err != nil {
		return nativereport.Scope{}, err
	}
	scope := nativereport.Scope{OwnerID: p.SubjectID, WorkspaceID: q.WorkspaceID, GroupID: q.GroupChatID, TopicID: q.TopicID, EmployeeID: q.EmployeeID, InvocationID: j.ID, SnapshotID: snap.SnapshotID, CutoffSeq: snap.CutoffSeq, Provider: j.Source.Provider, InstallationID: j.Source.InstallationID, ExternalChatID: j.Source.ExternalGroupID, APIDomain: domain}
	raw, _ := json.Marshal(scope)
	_, err = r.store.Pool.Exec(ctx, `INSERT INTO fusion_work_intakes(execution_id,invocation_id,owner_id,workspace_id,conversation_id,scope) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, execution, j.ID, p.SubjectID, q.WorkspaceID, q.ConversationID, raw)
	return scope, err
}
func (r *workReports) openIntakeRoot(ctx context.Context, p iam.Principal, j groups.Invocation, q grouphttp.ExecuteRequest) (collaborationrun.Root, error) {
	root, err := r.auto.service.ResolveOwnerWork(ctx, p, collaborationrun.WorkRouteQuery{OwnerUserID: p.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if !errors.Is(err, collaborationrun.ErrNotFound) {
		return root, err
	}
	return r.auto.service.OpenRoot(ctx, p, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceGroupInvocation, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: j.ID}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: q.ConversationID})
}

func publicIntakeTitle(text string) string {
	value := []rune(strings.TrimSpace(text))
	if len(value) > 100 {
		value = value[:100]
	}
	if len(value) == 0 {
		return "群附件联合调研"
	}
	return string(value)
}

// 明确回复上传消息时只使用该消息附件；普通讨论回复仍使用受权截止范围。
func replyMaterials(s gc.Snapshot, reply string) gc.Snapshot {
	if reply == "" {
		return s
	}
	selected := []gc.MaterialMessage{}
	for _, m := range s.MaterialMessages {
		for _, a := range m.Attachments {
			if m.MessageID == reply || a.MessageID == reply {
				selected = append(selected, m)
				break
			}
		}
	}
	if len(selected) > 0 {
		s.MaterialMessages = selected
	}
	return s
}

func (r *workReports) intakeLimit(ctx context.Context, p iam.Principal, root collaborationrun.Root, execution string) error {
	_, err := r.store.Pool.Exec(ctx, `UPDATE fusion_work_intakes SET phase='waiting_input',updated_at=now() WHERE execution_id=$1`, execution)
	if err != nil {
		return err
	}
	_ = r.projectCard(ctx, p, root)
	return groups.ErrWaitingContext
}

func intakeRequestMatches(j groups.Invocation, p iam.Principal, q grouphttp.ExecuteRequest) bool {
	return j.OwnerID == p.SubjectID && j.WorkspaceID == q.WorkspaceID && j.GroupID == q.GroupChatID && j.SnapshotID == q.SnapshotID
}

func (r *workReports) enqueueIntakeVersion(ctx context.Context, execution string, scope nativereport.Scope, summary *gc.MaterialSummary) error {
	if err := r.store.BindMaterials(ctx, scope, summary); err != nil {
		return err
	}
	_, err := r.store.Pool.Exec(ctx, `UPDATE fusion_work_intakes SET material_input_id=$2,phase='processing',updated_at=now() WHERE execution_id=$1`, execution, summary.InputID)
	return err
}

// 群任务先核验 RoleUse；环境准备可以等待，但不能挡住合法任务的受理与展示。
func (x groupChatExecution) groupEmployeeAdmission(ctx context.Context, p iam.Principal, id string, s employee.ExecutionScope) (employee.View, error) {
	if !x.hasIntakeContext(ctx) {
		return x.employees.PrepareExecution(ctx, p, id, s)
	}
	v, err := x.employees.Get(ctx, p, id, s)
	if err != nil {
		return v, err
	}
	if v.Lifecycle != employee.Active {
		return v, employee.ErrNotReady
	}
	return v, nil
}

func (x groupChatExecution) markIntakeSubmitted(ctx context.Context, id string) error {
	if x.reports == nil || x.reports() == nil {
		return nil
	}
	_, err := x.reports().store.Pool.Exec(ctx, `UPDATE fusion_work_intakes SET phase='submitted',updated_at=now() WHERE execution_id=$1 AND phase='ready'`, id)
	return err
}

func workPhaseLabel(phase string) string {
	labels := map[string]string{"collecting": "已受理，正在固定材料", "processing": "材料下载与解析中", "waiting_input": "等待发起人处理材料缺口", "ready": "材料已就绪，等待本人执行环境", "submitted": "已提交分析执行"}
	if label := labels[phase]; label != "" {
		return label
	}
	return "任务阶段待确认"
}
