package application

import (
	"context"
	"encoding/json"
	"errors"
	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"testing"
	"time"
)

func TestMaterialDownloadUsesCurrentOriginalInstallationAndNoUploaderPrincipal(t *testing.T) {
	t.Parallel()
	f, j, _, _ := newPendingMaterialWork(t)
	r := f.reports
	config := &fakeMessageChannelService{config: enterprise.MessageChannelConfig{ProviderConfig: enterprise.ProviderConfig{ID: "lark", OrganizationID: "org", ExternalTenantID: j.Source.TenantID, AppID: "app", Region: enterprise.ProviderRegionLark, MessageEnabled: true}, AppSecret: "installation-secret"}}
	r.channels = config
	j.Source.AppID = "app"
	c, err := r.materialConfiguration(t.Context(), j)
	if err != nil || c.AppSecret != "installation-secret" || c.Domain != "https://open.larksuite.com" {
		t.Fatal(c, err)
	}
	config.config.AppSecret = "rotated-secret"
	c, err = r.materialConfiguration(t.Context(), j)
	if err != nil || c.AppSecret != "rotated-secret" {
		t.Fatal("rotation lost", err)
	}
	config.config.AppID = "other"
	if _, err = r.materialConfiguration(t.Context(), j); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	config.config.AppID = "app"
	j.WorkspaceID = "other-workspace"
	if _, err = r.materialConfiguration(t.Context(), j); err == nil {
		t.Fatal("workspace changed")
	}
	j.WorkspaceID = "workspace"
	r.channels = nil
	if _, err = r.materialConfiguration(t.Context(), j); err == nil {
		t.Fatal("missing original installation accepted")
	}
	j.Source.ManagedAgentID = "role"
	if _, err = r.sourceDownloadConfiguration(t.Context(), j); err == nil {
		t.Fatal("role borrowed platform credentials")
	}
	r.sourceAuthority = nil
	if _, err = r.materialConfiguration(t.Context(), j); err == nil {
		t.Fatal("missing gate accepted")
	}
}

func TestPendingIntakeRecoveryGuardsAndWorkerShutdown(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	ctx := context.WithValue(iam.WithPrincipal(t.Context(), f.owner), materialFetcherKey{}, func(context.Context, gc.Attachment) ([]byte, error) { return nil, nil })
	x := groupChatExecution{reports: func() *workReports { return r }}
	if err := x.prepareIntake(ctx, f.owner, j.ID, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if err := x.prepareIntake(ctx, f.owner, j.ID, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	foreign := f.owner
	foreign.SubjectID = "foreign"
	if err := x.prepareIntake(ctx, foreign, j.ID, execution, q, message); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal("foreign owner resumed", err)
	}
	if err := x.prepareIntake(ctx, f.owner, "missing", execution, q, message); err == nil {
		t.Fatal("missing invocation accepted")
	}
	if err := x.prepareIntake(t.Context(), f.owner, j.ID, execution, q, message); err != nil {
		t.Fatal("non IM context unexpectedly used intake", err)
	}
	if phase, err := r.intakePhase(ctx, "absent"); err != nil || phase != "" {
		t.Fatal(phase, err)
	}
	if _, _, _, err := r.materialJob(ctx, "missing"); err == nil {
		t.Fatal("missing job accepted")
	}
	closed, cancel := context.WithCancel(t.Context())
	cancel()
	stop := r.auto.startMaterialWorkers(closed)
	stop()
	r.auto.reports = nil
	r.auto.startMaterialWorkers(t.Context())()
}

func TestFixedMaterialReportScopeRejectsForgedVersionAndIncompleteInput(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	if err := r.openIntake(t.Context(), f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(t.Context(), collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.scope(t.Context(), f.owner, root)
	if err != nil {
		t.Fatal(err)
	}
	var current nativereport.Scope
	if err = r.scopeFixedMaterials(t.Context(), &current, s); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal("pending input published", err)
	}
	s.MaterialDigest = "forged"
	if _, err = r.authorizeIntakeMaterial(t.Context(), s); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal(err)
	}
	if err = r.renderReportMaterials(t.Context(), &nativereport.Input{Materials: &gc.MaterialSummary{InputID: s.MaterialInputID, State: "processing"}}); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal(err)
	}
	if _, err = r.auto.DecideWorkMaterials(t.Context(), f.owner, nativereport.MaterialDecision{}); !errors.Is(err, nativereport.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = r.auto.DecideWorkMaterials(t.Context(), f.owner, nativereport.MaterialDecision{WorkspaceID: q.WorkspaceID, WorkID: "missing", InputID: "input", ExpectedRevision: 1, CommandID: "c", Action: "retry"}); err == nil {
		t.Fatal("missing work accepted")
	}
}

func TestPendingProofAndConversationBoundariesRejectSubstitution(t *testing.T) {
	t.Parallel()
	f, j, q, message := newPendingMaterialWork(t)
	r := f.reports
	execution := "group-execution-" + roleAutoDigest([]string{f.owner.SubjectID, q.WorkspaceID, j.ID})[:40]
	if err := r.openIntake(t.Context(), f.owner, j, execution, q, message); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	root, err := r.auto.repo.ResolveOwnerWork(t.Context(), collaborationrun.WorkRouteQuery{OwnerUserID: f.owner.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	a := r.auto.authority
	s, err := r.scope(t.Context(), f.owner, root)
	if err != nil {
		t.Fatal(err)
	}
	bad := s
	bad.SnapshotID = "changed"
	if err = r.intakeProjectionAllowed(t.Context(), f.owner, bad); err == nil {
		t.Fatal("snapshot substitution accepted")
	}
	changed := root
	changed.Audience.ID = "other"
	v, err := a.checkGroupIntake(t.Context(), f.owner, changed)
	if err != nil || !v.Revoked {
		t.Fatal(v, err)
	}
	changed = root
	changed.ConversationID = "other"
	if _, err = a.checkGroupIntake(t.Context(), f.owner, changed); err == nil {
		t.Fatal("conversation substituted")
	}
	if _, err = (roleAutoAuthority{}).checkGroupIntake(t.Context(), f.owner, root); err == nil {
		t.Fatal("missing intake authority accepted")
	}
	request := collaborationrun.RootProofRequest{Source: collaborationrun.SourceGroupInvocation, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: j.ID}
	if _, err = a.proveGroupIntake(t.Context(), f.owner, request, chat.Conversation{AgentBotID: "other"}); err == nil {
		t.Fatal("wrong coordinator")
	}
	detail := chat.ConversationDetail{Conversation: chat.Conversation{ID: "conv", UserID: "owner", WorkspaceID: "workspace"}, Turns: []chat.Turn{{ID: "t", Status: chat.TurnCanceled}}}
	if err = intakeTurnAllowed(detail, "t"); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatal(err)
	}
	if err = intakeTurnAllowed(detail, "missing"); !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatal(err)
	}
	detail.Turns[0].Status = chat.TurnSucceeded
	if err = intakeTurnAllowed(detail, "t"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	detail.Conversation.ContextStartAt = &now
	detail.Turns[0].CreatedAt = now.Add(-time.Hour)
	if err = intakeTurnAllowed(detail, "t"); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatal(err)
	}
	r.sourceAuthority = func(context.Context, groups.Invocation) (iam.Principal, error) {
		return iam.Principal{}, nativereport.ErrForbidden
	}
	if _, err = a.proveGroupIntake(t.Context(), f.owner, request, chat.Conversation{AgentBotID: collaborationrun.FusionBotAgentID}); err == nil {
		t.Fatal("revoked sender accepted")
	}
	if _, err = r.materialSource(t.Context(), j, gc.Attachment{}); err == nil {
		t.Fatal("source read after revocation")
	}
	if _, err = r.fetchMaterial(t.Context(), j, gc.Attachment{}); err == nil {
		t.Fatal("source downloaded after revocation")
	}
}

func TestReplySelectionAndMaterialInvalidationAreExplicit(t *testing.T) {
	t.Parallel()
	s := gc.Snapshot{MaterialMessages: []gc.MaterialMessage{{MessageReference: gc.MessageReference{MessageID: "upload-one"}, Attachments: []gc.Attachment{{MessageID: "om-one"}}}, {MessageReference: gc.MessageReference{MessageID: "upload-two"}, Attachments: []gc.Attachment{{MessageID: "om-two"}}}}}
	if selected := replyMaterials(s, "om-one"); len(selected.MaterialMessages) != 1 || selected.MaterialMessages[0].MessageID != "upload-one" {
		t.Fatal(selected)
	}
	if len(replyMaterials(s, "").MaterialMessages) != 2 || len(replyMaterials(s, "normal-message").MaterialMessages) != 2 {
		t.Fatal("ordinary reply narrowed materials")
	}
	if publicIntakeTitle("") != "群附件联合调研" || len([]rune(publicIntakeTitle(string(make([]byte, 101))))) > 100 {
		t.Fatal("title bounds")
	}
	if _, err := invalidMaterialSummary([]byte("invalid"), nil); !errors.Is(err, nativereport.ErrInvalid) {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(gc.MaterialSummary{Sources: []gc.MaterialSource{{ID: "one", State: "ready"}, {ID: "two", State: "partial"}}})
	if _, err := invalidMaterialSummary(raw, nil); err != nil {
		t.Fatal(err)
	}
}
