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
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedReclamationIdentity(t *testing.T, f *projectThreadRunnerFixture) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := identity.NewPostgresRepository(pool)
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, err := range []error{
		repo.CreateUser(t.Context(), identity.User{ID: f.owner.SubjectID, Email: "reclaim-fixture@example.test", DisplayName: "回收测试", Kind: identity.UserKindHuman, Status: identity.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}),
		repo.CreateWorkspace(t.Context(), identity.Workspace{ID: "workspace", Name: "回收测试", CreatedAt: now}),
		repo.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: f.owner.SubjectID, Role: identity.OrganizationMember, CreatedAt: now}),
		repo.UpsertMembership(t.Context(), identity.Membership{UserID: f.owner.SubjectID, WorkspaceID: "workspace", Role: identity.WorkspaceMember, CreatedAt: now}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	f.users, f.identities = repo, identity.NewService(repo)
	f.owner, err = f.identities.ResolveActivePrincipal(t.Context(), f.owner.SubjectID)
	if err != nil || !f.owner.CanAccessWorkspace("workspace") {
		t.Fatal(f.owner, err)
	}
}

func (w *threadWorkRunnerFixture) revokeIdentity(kind string) {
	w.t.Helper()
	if kind == "membership" {
		if err := w.runner.users.DeleteMembership(w.t.Context(), w.root.OwnerUserID, "workspace"); err != nil {
			w.t.Fatal(err)
		}
		return
	}
	user, err := w.runner.users.FindUserByID(w.t.Context(), w.root.OwnerUserID)
	if err != nil {
		w.t.Fatal(err)
	}
	user.Status = identity.UserSuspended
	if _, err = w.runner.users.SaveUser(w.t.Context(), user, user.Revision); err != nil {
		w.t.Fatal(err)
	}
}

func (w *threadWorkRunnerFixture) reconcileRevocation() {
	w.t.Helper()
	reconciler, err := collaborationrun.NewReconciler(collaborationrun.ReconcilerConfig{Repository: w.auto.repo, Control: w.auto.control, Submitter: w.auto, Checker: w.auto.authority, Owner: "real-identity-revocation", LeaseTTL: time.Minute, PollInterval: time.Second, AuthorityInterval: time.Nanosecond, BatchSize: 100})
	if err != nil {
		w.t.Fatal(err)
	}
	report, err := reconciler.RunOnce(w.t.Context())
	if err != nil || report.RevokedRoots != 1 || len(report.Errors) != 0 {
		w.t.Fatal(report, err)
	}
}

func (w *threadWorkRunnerFixture) assertOrdinaryClientForbidden() {
	w.t.Helper()
	for _, operation := range []string{"get", "accept", "start", "cancel", api.OperationTurnExecutionGet, api.OperationTurnWaitStopped} {
		_, err := w.runner.client.CallAgentConversation(w.t.Context(), w.root.OwnerUserID, api.Request{Operation: operation, WorkspaceID: w.root.WorkspaceID, ConversationID: w.root.ConversationID, TurnID: w.source.Turn.ID})
		if !errors.Is(err, conversationworkspace.ErrForbidden) {
			w.t.Fatalf("ordinary %s: %v", operation, err)
		}
	}
	_, err := w.runner.app.GetConversation(w.t.Context(), w.runner.owner, "workspace", w.seed.Main.ID)
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		w.t.Fatal("ordinary Application read retained authority", err)
	}
}

func TestThreadWorkReclamationAfterRealIdentityRevocation(t *testing.T) {
	for _, kind := range []string{"membership", "disabled"} {
		t.Run(kind, func(t *testing.T) {
			w := newThreadWorkRunnerFixtureWithSetup(t, func(f *projectThreadRunnerFixture) { seedReclamationIdentity(t, f) })
			child := w.submit(w.seed.First.ID, "revoked-child", "[thread-work:hold] child", w.source.Turn.ID)
			w.marker(child.Turn.ID, "started")
			w.revokeIdentity(kind)
			w.assertOrdinaryClientForbidden()
			w.reconcileRevocation()
			w.auto.mainTargets, w.auto.conversations = nil, nil
			root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
			if err != nil || root.State != collaborationrun.RootCancelling || root.StopKind != collaborationrun.StopRevoke {
				t.Fatal(root, err)
			}
			if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
				t.Fatal(err)
			}
			if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.marker(child.Turn.ID, "cancel")
			w.marker(w.source.Turn.ID, "cancel")
			w.slots(1)
			check, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			err = w.auto.reconcileThreadExecutions(check)
			cancel()
			if err == nil {
				t.Fatal("revoked executor ACK was accepted as exit")
			}
			w.slots(1)
			w.release(child.Turn.ID)
			w.drain()
			root, err = w.auto.repo.GetRoot(t.Context(), root.ID)
			if err != nil || root.State != collaborationrun.RootCancelling {
				t.Fatal("mother barrier was released early", root, err)
			}
			w.release(w.source.Turn.ID)
			if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
				t.Fatal(err)
			}
			root, err = w.auto.repo.GetRoot(t.Context(), root.ID)
			if err != nil || root.State != collaborationrun.RootCancelled {
				t.Fatal(root, err)
			}
			w.assertOrdinaryClientForbidden()
		})
	}
}
