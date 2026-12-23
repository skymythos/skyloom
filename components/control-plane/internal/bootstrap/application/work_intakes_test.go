package application

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"strings"
	"testing"
	"time"
)

func newPendingMaterialWork(t *testing.T) (*reportIntegration, groups.Invocation, grouphttp.ExecuteRequest, gc.Event) {
	t.Helper()
	f := newReportIntegration(t)
	r := f.reports
	if _, _, err := r.auto.repo.RequestStop(t.Context(), f.root.ID, collaborationrun.StopCancel, "fixture replacement"); err != nil {
		t.Fatal(err)
	}
	r.materials = &groupmaterials.Service{Pool: r.store.Pool, Bodies: r.bodies}
	if err := r.materials.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	authority := r.auto.authority
	authority.intakes = &groupIntakeAuthority{reports: r}
	r.auto.authority = authority
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: r.auto.repo, Authority: authority, Targets: authority, Checker: authority, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "pending-test"})
	if err != nil {
		t.Fatal(err)
	}
	r.auto.service = service
	channel := groups.Channel{Provider: "lark", InstallationID: "installation", ExternalGroupID: "chat", NamespaceID: groups.ChannelNamespace("lark", "org", "tenant")}
	a := gc.Attachment{ID: strings.Repeat("c", 64), MessageID: "om-unbound-file", Name: "plan.docx", ResourceKey: "file-test", Kind: "file"}
	if _, err = r.groups.Collect(t.Context(), groups.CollectRequest{Channel: channel, Author: gc.ExternalAuthor{Provider: "lark", TenantID: "tenant", AppID: "app", Subject: "unbound-member"}, ExternalMessageID: a.MessageID, Text: "[上传附件]", Attachments: []gc.Attachment{a}}); err != nil {
		t.Fatal(err)
	}
	var sourceRaw []byte
	if err = r.store.Pool.QueryRow(t.Context(), `SELECT source FROM fusion_group_invocations LIMIT 1`).Scan(&sourceRaw); err != nil {
		t.Fatal(err)
	}
	var source groups.InvocationSource
	if err = json.Unmarshal(sourceRaw, &source); err != nil {
		t.Fatal(err)
	}
	source.ExternalMessageID = "new-material-task"
	sent, err := r.groups.Ingress(t.Context(), f.owner, groups.IngressRequest{Channel: channel, ExternalMessageID: source.ExternalMessageID, Text: "结合方案调研", TargetActorID: "employee", Invocation: &source})
	if err != nil {
		t.Fatal(err)
	}
	j, claimed, err := r.groups.ClaimInvocation(t.Context(), "lark", "installation", time.Minute)
	if err != nil || !claimed {
		t.Fatal("invocation", err)
	}
	snap, err := r.groups.Context(t.Context(), f.owner, groups.ReadRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, CutoffSeq: &j.Seq})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.groups.FreezeInvocationSnapshot(t.Context(), j, snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	j.SnapshotID = snap.SnapshotID
	q := grouphttp.ExecuteRequest{WorkspaceID: j.WorkspaceID, GroupChatID: j.GroupID, TopicID: j.TopicID, MessageID: j.MessageID, EmployeeID: j.EmployeeID, ConversationID: "conv", SnapshotID: j.SnapshotID, CutoffSeq: j.Seq}
	return f, j, q, sent.Event
}

func TestLarkCreatesSameVisibleWorkBeforeDownloadingAndWithoutNativeTurn(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	downloaded := 0
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-file", nil
	}
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) {
		downloaded++
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("word/document.xml")
		_, _ = w.Write([]byte("<document><p><t>Plan A 1200 USD</t></p></document>"))
		_ = z.Close()
		return b.Bytes(), nil
	}
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	ctx := iam.WithPrincipal(t.Context(), f.owner)
	if err := r.openIntake(ctx, f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if downloaded != 0 {
		t.Fatal("download happened before visible Work")
	}
	root, err := r.auto.repo.ResolveOwnerWork(ctx, collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if root.Source != collaborationrun.SourceGroupInvocation || root.SourceTurnID != j.ID {
		t.Fatal("forged native turn", root)
	}
	work, err := r.store.GetWork(ctx, root.ID)
	if err != nil || work.Phase != "processing" || work.Materials.Total != 1 {
		t.Fatalf("not visible: %+v %v", work, err)
	}
	var cards int
	if err = r.store.Pool.QueryRow(ctx, `SELECT count(*) FROM fusion_work_cards WHERE root_id=$1`, root.ID).Scan(&cards); err != nil || cards != 1 {
		t.Fatal("initial work card missing", err)
	}
	if err = r.processMaterialQueue(ctx); err != nil {
		t.Fatal(err)
	}
	done, err := r.store.GetWork(ctx, root.ID)
	if err != nil || done.ID != work.ID || done.Phase != "ready" || done.RequirementRevision != 1 || done.Materials.Revision != 1 || downloaded != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	if _, err = r.auto.authority.CheckAuthority(ctx, root); err != nil {
		t.Fatal("pending work authority", err)
	}
}

func TestCriticalMaterialFailureWaitsForInitiatorAndDecisionIsVersioned(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "", groupmaterials.ErrSourceUnavailable
	}
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) {
		t.Fatal("unavailable source downloaded")
		return nil, nil
	}
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	ctx := iam.WithPrincipal(t.Context(), f.owner)
	if err := r.openIntake(ctx, f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if err := r.processMaterialQueue(ctx); err != nil {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(ctx, collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	work, err := r.store.GetWork(ctx, root.ID)
	if err != nil || work.Phase != "waiting_input" || work.Materials.Failed != 1 {
		t.Fatalf("missing material passed: %+v %v", work, err)
	}
	decision := nativereport.MaterialDecision{WorkspaceID: q.WorkspaceID, WorkID: work.ID, InputID: work.Materials.InputID, ExpectedRevision: work.Materials.Revision, CommandID: "owner-partial", Action: "accept_partial"}
	other := f.owner
	other.SubjectID = "other"
	if _, err = r.auto.DecideWorkMaterials(ctx, other, decision); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal("non-owner decision accepted", err)
	}
	result, err := r.auto.DecideWorkMaterials(ctx, f.owner, decision)
	if err != nil || result.Phase != "ready" || !result.Materials.AcceptedPartial || result.RequirementRevision != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	if _, err = r.auto.DecideWorkMaterials(ctx, f.owner, decision); err != nil {
		t.Fatal("decision replay", err)
	}
	decision.CommandID = "stale"
	decision.ExpectedRevision++
	if _, err = r.auto.DecideWorkMaterials(ctx, f.owner, decision); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal("stale decision accepted", err)
	}
}

func TestSourceWithdrawalBlocksUnsubmittedWorkAndRetryPreservesWorkRequirement(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "", groupmaterials.ErrSourceUnavailable
	}
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	ctx := iam.WithPrincipal(t.Context(), f.owner)
	if err := r.openIntake(ctx, f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if err := r.processMaterialQueue(ctx); err != nil {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(ctx, collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	work, err := r.store.GetWork(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	decision := nativereport.MaterialDecision{WorkspaceID: q.WorkspaceID, WorkID: root.ID, InputID: work.Materials.InputID, ExpectedRevision: work.Materials.Revision, CommandID: "retry-original", Action: "retry"}
	next, err := r.auto.DecideWorkMaterials(ctx, f.owner, decision)
	if err != nil || next.ID != work.ID || next.Materials.Revision != 2 || next.RequirementRevision != 1 {
		t.Fatalf("%+v %v", next, err)
	}
	replay, err := r.auto.DecideWorkMaterials(ctx, f.owner, decision)
	if err != nil || replay.Materials.InputID != next.Materials.InputID {
		t.Fatal("ambiguous retry duplicated input", err)
	}
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound-file", nil
	}
	r.downloadMaterial = func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error) {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("word/document.xml")
		_, _ = w.Write([]byte("<document><p><t>Plan A</t></p></document>"))
		_ = z.Close()
		return b.Bytes(), nil
	}
	if err = r.processMaterialQueue(ctx); err != nil {
		t.Fatal(err)
	}
	r.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "", groupmaterials.ErrSourceUnavailable
	}
	if err = r.checkIntakeMaterials(ctx, execution); !errors.Is(err, groupmaterials.ErrSourceUnavailable) {
		t.Fatal("withdrawn cached source accepted", err)
	}
	blocked, err := r.store.GetWork(ctx, root.ID)
	if err != nil || blocked.Phase != "waiting_input" || blocked.Materials.Failed != 1 {
		t.Fatalf("%+v %v", blocked, err)
	}
	decision.CommandID = "cannot-use-withdrawn-cache"
	decision.InputID = blocked.Materials.InputID
	decision.ExpectedRevision = blocked.Materials.Revision
	decision.Action = "accept_partial"
	if _, err = r.auto.DecideWorkMaterials(ctx, f.owner, decision); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal("owner decision bypassed source withdrawal", err)
	}
}
