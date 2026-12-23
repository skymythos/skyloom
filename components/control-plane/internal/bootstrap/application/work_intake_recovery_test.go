package application

import (
	"context"
	"errors"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestIntakeTransientSourceOutagePreservesReadyInputAndRevokedTurnStopsWork(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	if err := r.openIntake(t.Context(), f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-file", nil
	}
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) { return intakeDocument(), nil }
	if err := r.processMaterialQueue(t.Context()); err != nil {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(t.Context(), collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	outage := errors.New("temporary provider network outage")
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) { return "", outage }
	if err = r.checkIntakeMaterials(t.Context(), execution); !errors.Is(err, outage) {
		t.Fatal(err)
	}
	phase, err := r.intakePhase(t.Context(), execution)
	if err != nil || phase != "ready" {
		t.Fatal("network outage became permanent revocation", phase, err)
	}
	if _, err = r.store.Pool.Exec(t.Context(), `INSERT INTO fusion_group_executions(id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,request_digest,native_key,machine_id,turn_id,state) VALUES($1,'owner','workspace',$2,$3,$4,'employee','conv',$5,$6,'request',$1,'machine','turn','accepted')`, execution, j.GroupID, j.TopicID, j.MessageID, j.SnapshotID, j.Seq); err != nil {
		t.Fatal(err)
	}
	a := r.auto.authority
	if err = a.intakeConversationAllowed(t.Context(), f.owner, root); err != nil {
		t.Fatal("accepted original turn denied", err)
	}
	c := a.chat.(*autoChat)
	c.detail.Turns[0].Status = chat.TurnCanceled
	if err = a.intakeConversationAllowed(t.Context(), f.owner, root); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatal("canceled turn continued", err)
	}
	verdict, err := a.checkGroupIntake(t.Context(), f.owner, root)
	if err != nil || !verdict.Revoked {
		t.Fatal("revoked turn not stopped", verdict, err)
	}
}

func TestIntakeStorageOutageCannotAdmitParseOrPublishCachedMaterials(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	if err := r.openIntake(t.Context(), f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	r.store.Pool.Close()
	if _, err := r.intakePhase(t.Context(), execution); err == nil {
		t.Fatal("storage outage lost intake state")
	}
	if err := r.processMaterialQueue(t.Context()); err == nil {
		t.Fatal("storage outage reported parse success")
	}
	if _, err := r.proveIntakeScope(t.Context(), f.owner, collaborationrun.RootProofRequest{TurnID: j.ID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID}); err == nil {
		t.Fatal("storage outage admitted Work")
	}
	if _, err := r.authorizeIntakeMaterial(t.Context(), nativereport.Scope{MaterialInputID: "input"}); err == nil {
		t.Fatal("cached input authorized without current storage")
	}
	if err := r.scopeFixedMaterials(t.Context(), &nativereport.Scope{}, nativereport.Scope{RootID: "root", MaterialInputID: "input"}); err == nil {
		t.Fatal("frozen version authorized without storage")
	}
	if err := r.invalidateIntake(t.Context(), execution, "input", groupmaterials.ErrExpired); err == nil {
		t.Fatal("expiry transition succeeded without storage")
	}
}
