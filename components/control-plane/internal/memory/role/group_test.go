package rolememory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type explicitGroupGrant struct{ denied bool }

func (g *explicitGroupGrant) AuthorizeGroupRoleMemory(_ context.Context, p identity.Principal, _ Action, s Scope) error {
	if g.denied || p.SubjectID != "alice" || s.Audience.Kind != AudienceGroup || s.Audience.ID != "group-fixed" {
		return ErrForbidden
	}
	return nil
}
func TestGroupSnapshotUsesOnlyExplicitSharedScopeAndRechecksConsent(t *testing.T) {
	grant := &explicitGroupGrant{}
	store := openStore(t, testRoot(t), func(c *Config) { c.Groups = grant })
	alice := principal("alice")
	_, err := store.Put(t.Context(), alice, PutRequest{Scope: Scope{AgentID: "agent", Kind: KindBusiness, Audience: Audience{Kind: AudienceUser, ID: "alice"}, WorkspaceID: "ws", ProjectID: "project"}, EntryID: "private", Title: "secret", Content: "private-only-marker", IdempotencyKey: "private-write", Origin: OriginUser})
	if err != nil {
		t.Fatal(err)
	}
	shared := Scope{AgentID: "agent", Kind: KindBusiness, Audience: Audience{Kind: AudienceGroup, ID: "group-fixed"}, WorkspaceID: "ws", ProjectID: "project"}
	_, err = store.Put(t.Context(), alice, PutRequest{Scope: shared, EntryID: "shared", Title: "shared", Content: "shared-marker", IdempotencyKey: "shared-write", Origin: OriginUser})
	if err != nil {
		t.Fatal(err)
	}
	frame := frameFor("alice", "agent", "ws", "project")
	frame.Audience = shared.Audience
	snap, err := store.Freeze(t.Context(), alice, "group-invocation", frame)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snap.Text, "shared-marker") || strings.Contains(snap.Text, "private-only-marker") || len(snap.Entries) != 1 {
		t.Fatalf("group snapshot mixed private entries: %+v", snap.Entries)
	}
	if _, err = store.Replay(t.Context(), alice, "group-invocation", frame); err != nil {
		t.Fatal(err)
	}
	grant.denied = true
	if _, err = store.Replay(t.Context(), alice, "group-invocation", frame); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked replay=%v", err)
	}
	if _, err = store.List(t.Context(), alice, shared, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked list=%v", err)
	}
}
