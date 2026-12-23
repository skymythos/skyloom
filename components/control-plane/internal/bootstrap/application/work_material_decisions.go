package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func (a *roleAutoRuntime) DecideWorkMaterials(ctx context.Context, p iam.Principal, q nativereport.MaterialDecision) (nativereport.Work, error) {
	if !a.hasMaterialDecision(q) {
		return nativereport.Work{}, nativereport.ErrInvalid
	}
	root, err := a.repo.GetRoot(ctx, q.WorkID)
	if err != nil {
		return nativereport.Work{}, err
	}
	if !materialDecisionOwner(root, p, q) {
		return nativereport.Work{}, nativereport.ErrForbidden
	}
	ctx = iam.WithPrincipal(ctx, p)
	scope, err := a.reports.scope(ctx, p, root)
	if err != nil {
		return nativereport.Work{}, err
	}
	if err = a.reports.authorizeSource(ctx, scope); err != nil {
		return nativereport.Work{}, err
	}
	if replay, e := a.reports.store.MaterialDecisionReplay(ctx, q); e != nil {
		return nativereport.Work{}, e
	} else if replay {
		return a.reports.store.GetWork(ctx, root.ID)
	}
	summary, err := a.reports.decisionMaterials(ctx, p, q)
	if err != nil {
		return nativereport.Work{}, err
	}
	if err = a.reports.store.DecideMaterials(ctx, scope, q, summary); err != nil {
		return nativereport.Work{}, err
	}
	_ = a.reports.projectCard(ctx, p, root)
	return a.reports.store.GetWork(ctx, root.ID)
}
func materialDecisionOwner(root collaborationrun.Root, p iam.Principal, q nativereport.MaterialDecision) bool {
	return root.OwnerUserID == p.SubjectID && root.WorkspaceID == q.WorkspaceID && !p.IsService() && p.Status == iam.UserActive
}
func (r *workReports) decisionMaterials(ctx context.Context, p iam.Principal, q nativereport.MaterialDecision) (*gc.MaterialSummary, error) {
	summary, err := r.store.MaterialByInput(ctx, q.WorkID, q.InputID)
	if err != nil {
		return nil, err
	}
	if summary == nil {
		return nil, nativereport.ErrConflict
	}
	if q.Action == "retry" {
		return r.retryMaterialInput(ctx, p, q)
	}
	if err = r.checkInputSources(ctx, q.InputID); err != nil {
		return nil, nativereport.ErrForbidden
	}
	return summary, nil
}

func (r *workReports) retryMaterialInput(ctx context.Context, p iam.Principal, q nativereport.MaterialDecision) (*gc.MaterialSummary, error) {
	var execution, invocation, conversation string
	err := r.store.Pool.QueryRow(ctx, `SELECT execution_id,invocation_id,conversation_id FROM fusion_work_intakes WHERE root_id=$1 AND material_input_id=$2`, q.WorkID, q.InputID).Scan(&execution, &invocation, &conversation)
	if err != nil {
		return nil, err
	}
	j, err := r.intakeInvocation(ctx, invocation)
	if err != nil {
		return nil, err
	}
	snap, err := r.groups.Context(ctx, p, groupchat.ReadRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, CutoffSeq: &j.Seq})
	if err != nil {
		return nil, err
	}
	if snap.SnapshotID != j.SnapshotID {
		return nil, nativereport.ErrConflict
	}
	summary, err := r.materials.Retry(ctx, groupmaterials.Scope{ExecutionID: execution, OwnerID: p.SubjectID, WorkspaceID: j.WorkspaceID, ConversationID: conversation}, q.InputID, q.CommandID)
	return &summary, err
}

func (a *roleAutoRuntime) hasMaterialDecision(q nativereport.MaterialDecision) bool {
	return a.reports != nil && q.Valid()
}
