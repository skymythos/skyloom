package application

import (
	"context"
	"errors"
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runtime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestGroupSandboxRouterRestoresConversationAndRejectsConflictingHint(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	intent := groupExecutionIntent{OwnerID: f.p.SubjectID, WorkspaceID: f.q.WorkspaceID, ConversationID: "group-conversation", GroupID: f.g.ID}
	if err := store.RegisterConversation(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	router := groupSandboxRouter{pool: store.pool}
	for _, ws := range []string{f.q.WorkspaceID, ""} {
		id, err := router.groupID(t.Context(), f.p, api.Request{WorkspaceID: ws, ConversationID: intent.ConversationID})
		if err != nil || id != f.g.ID {
			t.Fatalf("restored=%q err=%v", id, err)
		}
	}
	ctx := context.WithValue(t.Context(), groupSandboxRouteKey{}, "other-group")
	if _, err := router.groupID(ctx, f.p, api.Request{ConversationID: intent.ConversationID}); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("conflicting hint: %v", err)
	}
	revoked := f.p
	revoked.WorkspaceIDs = nil
	_, matched, err := router.resolve(t.Context(), revoked, api.Request{ConversationID: intent.ConversationID})
	if !matched || !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("revoked route matched=%t err=%v", matched, err)
	}
	other := iam.Principal{SubjectID: "other", WorkspaceIDs: f.p.WorkspaceIDs}
	if id, err := router.groupID(t.Context(), other, api.Request{ConversationID: intent.ConversationID}); err != nil || id != "" {
		t.Fatalf("cross-user lookup: %q %v", id, err)
	}
}

func TestGroupSandboxRouterRestoresNativeKeyWithoutPersonalFallback(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	intent := groupExecutionIntent{ID: "route-intent", OwnerID: f.p.SubjectID, WorkspaceID: f.q.WorkspaceID, GroupID: f.g.ID, NativeKey: "native-key", Fingerprint: "digest"}
	if err := store.SaveIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	router := groupSandboxRouter{pool: store.pool}
	id, err := router.groupID(t.Context(), f.p, api.Request{WorkspaceID: f.q.WorkspaceID, IdempotencyKey: intent.NativeKey})
	if err != nil || id != f.g.ID {
		t.Fatalf("native key route=%q %v", id, err)
	}
}

func TestGroupRuntimeConstraintPinsActorEnvironmentAndGeneration(t *testing.T) {
	t.Parallel()
	access := runtime.Access{EnvironmentID: "group-environment", Generation: 3}
	base := environment.RuntimeConstraint{OwnerID: "actor", EnvironmentID: access.EnvironmentID, Generation: 3}
	if !groupRuntimeMatchesConstraint(t.Context(), "actor", access) {
		t.Fatal("unconstrained route rejected")
	}
	for _, mutate := range []func(*environment.RuntimeConstraint){
		func(v *environment.RuntimeConstraint) {},
		func(v *environment.RuntimeConstraint) { v.OwnerID = "other" },
		func(v *environment.RuntimeConstraint) { v.EnvironmentID = "personal" },
		func(v *environment.RuntimeConstraint) { v.Generation++ },
		func(v *environment.RuntimeConstraint) { v.MachineID = "machine" },
	} {
		value := base
		mutate(&value)
		got := groupRuntimeMatchesConstraint(environment.WithRuntimeConstraint(t.Context(), value), "actor", access)
		if got != (value == base) {
			t.Fatalf("constraint=%+v accepted=%t", value, got)
		}
	}
}
