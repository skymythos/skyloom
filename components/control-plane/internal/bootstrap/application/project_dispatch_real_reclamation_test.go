package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type projectDispatchRealReclamation struct {
	runtime *roleAutoRuntime
	runner  *projectThreadRunnerFixture
}

// 首次自然目标提交前安装正式root准入与回执回收；不创建假source或预先打开工作。
func newProjectDispatchRealReclamation(t *testing.T, f *projectThreadRunnerFixture) *projectDispatchRealReclamation {
	t.Helper()
	if f.identities == nil || f.users == nil {
		t.Fatal("real identity repository must be installed before reclamation")
	}
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	authority := roleAutoAuthority{principals: f.identities, users: f.users, chat: f.app, now: repo.Now}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: authority, Checker: authority, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "real-project-thread-supervisor"})
	if err != nil {
		t.Fatal(err)
	}
	a := &roleAutoRuntime{repo: repo, service: service, authority: authority, conversations: f.app, ack: f.local, mainTargets: threadMainTarget{owner: f.owner.SubjectID}}
	a.reclamation, err = conversationworkspace.NewExecutionReclaimer(a.authorizeExecutionReclamation, func(_ context.Context, b conversationworkspace.RegisteredTurn) (conversationworkspace.RuntimeAccess, error) {
		if b.OwnerUserID != f.owner.SubjectID || b.TargetID != "thread-fixture-env" || b.TargetKind != string(collaborationrun.TargetDevelopmentEnvironment) || b.Generation != 7 {
			return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrForbidden
		}
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + f.address.Load().(string), Generation: 7}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.local.SetThreadWorkAdmission(a); err != nil {
		t.Fatal(err)
	}
	f.app.HandleCollaborationBatch = a.HandleBatch
	f.app.DispatchRootAdmission = func(ctx context.Context, p identity.Principal, source workspaceagent.Turn, _ string) error {
		_, err := (webLedBridge{auto: a}).fusionRoot(ctx, p, source.WorkspaceID, source.ConversationID, source.ID, true)
		if err != nil {
			t.Logf("formal project dispatch root admission failed: %v", err)
		}
		return err
	}
	return &projectDispatchRealReclamation{runtime: a, runner: f}
}
func (r *projectDispatchRealReclamation) Reconcile(ctx context.Context) error {
	p, err := r.runner.identities.ResolveActivePrincipal(ctx, r.runner.owner.SubjectID)
	if err != nil {
		return err
	}
	return errors.Join(r.runtime.reconcileNativeRoots(ctx), r.runtime.reconcileThreadExecutions(ctx), r.runner.app.ReconcileCollaboration(ctx, p))
}
