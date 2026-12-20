package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestGroupSandboxRoutingAcquiresGroupRuntimeAndReleasesExactlyOnce(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	service, repo := newRoutedGroupService(t, f)
	store := f.x.receipts.(postgresGroupExecutions)
	if err := store.RegisterConversation(t.Context(), groupExecutionIntent{OwnerID: f.p.SubjectID, WorkspaceID: "workspace", ConversationID: "shared", GroupID: f.g.ID}); err != nil {
		t.Fatal(err)
	}
	router := groupSandboxRouter{pool: store.pool, runtime: service}
	ctx, cancel := context.WithCancel(t.Context())
	access, matched, err := router.resolve(ctx, f.p, api.Request{WorkspaceID: "workspace", ConversationID: "shared"})
	if err != nil || !matched || access.GroupID != f.g.ID || access.Generation != 1 || access.BaseURL == "" {
		t.Fatalf("group route: %+v matched=%t err=%v", access, matched, err)
	}
	record, err := repo.Read(t.Context(), f.g.ID)
	if err != nil || len(record.Leases) != 1 || record.Spec.OwnerID != f.g.ID {
		t.Fatalf("group lease/owner: %+v %v", record, err)
	}
	cancel()
	access.Close()
	access.Close()
	record, err = repo.Read(t.Context(), f.g.ID)
	if err != nil || len(record.Leases) != 0 {
		t.Fatalf("acceptance cancellation leaked lease: %+v %v", record, err)
	}
	pinned := environment.WithRuntimeConstraint(t.Context(), environment.RuntimeConstraint{OwnerID: f.p.SubjectID, EnvironmentID: "personal", Generation: access.Generation})
	_, matched, err = router.resolve(pinned, f.p, api.Request{ConversationID: "shared"})
	if !matched || !errors.Is(err, workspace.ErrUnavailable) {
		t.Fatalf("pinned personal target accepted: %t %v", matched, err)
	}
	record, err = repo.Read(t.Context(), f.g.ID)
	if err != nil || len(record.Leases) != 0 {
		t.Fatalf("mismatched target leaked lease: %+v %v", record, err)
	}
}

func TestGroupExecutionTargetsPreserveActorAndRejectRevokedGroup(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	service, repo := newRoutedGroupService(t, f)
	router := groupSandboxRouter{pool: f.x.receipts.(postgresGroupExecutions).pool, runtime: service}
	resolver := groupExecutionTargets{router: router, fallback: f.target}
	fallback, err := resolver.ResolveExecutionTarget(t.Context(), f.p, "workspace", "private")
	if err != nil || fallback != f.target.target {
		t.Fatalf("personal target: %+v %v", fallback, err)
	}
	ctx := context.WithValue(t.Context(), groupSandboxRouteKey{}, f.g.ID)
	target, err := resolver.ResolveExecutionTarget(ctx, f.p, "workspace", "shared")
	if err != nil || target.Kind != collaboration.ExecutionTargetCloud || target.OwnerID != f.p.SubjectID || target.EnvironmentID == f.target.target.EnvironmentID {
		t.Fatalf("wrong execution identity: %+v %v", target, err)
	}
	f.x.sandboxes = service
	actual, closeRoute, err := f.x.executionTarget(ctx, f.p, f.q)
	if err != nil || actual != target {
		t.Fatalf("foreground target: %+v %v", actual, err)
	}
	closeRoute()
	record, err := repo.Read(t.Context(), f.g.ID)
	if err != nil || len(record.Leases) != 0 {
		t.Fatalf("target resolver retained lease: %+v %v", record, err)
	}
	_, err = router.pool.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resolver.ResolveExecutionTarget(ctx, f.p, "workspace", "shared"); !errors.Is(err, groups.ErrDissolved) {
		t.Fatalf("revoked target fell back: %v", err)
	}
	if _, _, err = f.x.executionTarget(ctx, f.p, f.q); !errors.Is(err, groups.ErrDissolved) {
		t.Fatalf("foreground target bypassed dissolution: %v", err)
	}
}

func TestGroupSandboxHintCannotBypassWorkspaceOrCurrentGroup(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	service, _ := newRoutedGroupService(t, f)
	router := groupSandboxRouter{pool: f.x.receipts.(postgresGroupExecutions).pool, runtime: service}
	ctx := context.WithValue(t.Context(), groupSandboxRouteKey{}, f.g.ID)
	if _, matched, err := router.resolve(ctx, f.p, api.Request{WorkspaceID: "foreign"}); !matched || !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("workspace bypass: %t %v", matched, err)
	}
	ctx = context.WithValue(t.Context(), groupSandboxRouteKey{}, "missing-group")
	if _, matched, err := router.resolve(ctx, f.p, api.Request{}); !matched || err == nil {
		t.Fatalf("unknown group fell back: %t %v", matched, err)
	}
}
