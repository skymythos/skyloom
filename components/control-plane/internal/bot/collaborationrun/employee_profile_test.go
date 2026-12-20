package collaborationrun

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
)

func TestPostgresEmployeeProfileIsolation(t *testing.T) {
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, pgtest.Isolated(t))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	repo, e := NewPostgresRepository(pool)
	if e != nil {
		t.Fatal(e)
	}
	if e = repo.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	if e = repo.Migrate(ctx); e != nil {
		t.Fatalf("repeat migration: %v", e)
	}
	first := RoleUseProfile{OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", AgentID: "role", ReleaseID: "release", EmployeeID: "employee-one", CapabilityDigest: "digest-one", ProfileDigest: "profile-one"}
	v, e := repo.SaveRoleProfile(ctx, first)
	if e != nil || v.Revision != 1 {
		t.Fatalf("first %v %v", v, e)
	}
	second := first
	second.EmployeeID = "employee-two"
	second.CapabilityDigest = "digest-two"
	second.ProfileDigest = "profile-two"
	v, e = repo.SaveRoleProfile(ctx, second)
	if e != nil || v.Revision != 1 {
		t.Fatalf("second independent CAS %v %v", v, e)
	}
	legacy := first
	legacy.EmployeeID = ""
	legacy.CapabilityDigest = "digest-legacy"
	legacy.ProfileDigest = "profile-legacy"
	if _, e = repo.SaveRoleProfile(ctx, legacy); e != nil {
		t.Fatal(e)
	}
	for _, test := range []struct{ id, digest string }{{"employee-one", "digest-one"}, {"employee-two", "digest-two"}, {"", "digest-legacy"}} {
		q := ProfileQuery{OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: test.id}
		got, err := repo.ResolveRoleProfile(ctx, q)
		if err != nil || got.Status != "ready" || got.Profile.CapabilityDigest != test.digest || got.Profile.EmployeeID != test.id {
			t.Fatalf("exact isolation %s: %v %v", test.id, got, err)
		}
	}
	for _, q := range []ProfileQuery{{OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: "employee-two", FrozenDigest: "profile-one"}, {OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: "employee-two", CapabilityDigest: "digest-one"}, {OwnerUserID: "other", WorkspaceID: "ws", AgentID: "role", EmployeeID: "employee-one"}, {OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: "unknown", ReleaseDefaultDigest: "legacy-default"}} {
		got, e := repo.ResolveRoleProfile(ctx, q)
		if e != nil || got.Status != "blocked" {
			t.Fatalf("cross profile admitted %v %v", got, e)
		}
	}
	first.ExpectedRevision = 1
	first.ProfileDigest = "profile-one-r2"
	if v, e = repo.SaveRoleProfile(ctx, first); e != nil || v.Revision != 2 {
		t.Fatalf("own CAS %v %v", v, e)
	}
	if _, e = repo.SaveRoleProfile(ctx, first); !errors.Is(e, ErrIdempotencyConflict) {
		t.Fatalf("stale CAS %v", e)
	}
	projectOnly := first
	projectOnly.EmployeeID = "project-employee"
	projectOnly.ProjectID = "project-private"
	projectOnly.ExpectedRevision = 0
	projectOnly.CapabilityDigest = "project-cap"
	projectOnly.ProfileDigest = "project-profile"
	if _, e = repo.SaveRoleProfile(ctx, projectOnly); e != nil {
		t.Fatal(e)
	}
	for _, q := range []ProfileQuery{{OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: "project-employee", ProjectID: "other-project", CapabilityDigest: "project-cap"}, {OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role", EmployeeID: "project-employee", ProjectID: "other-project", ExplicitRevision: 1}} {
		got, err := repo.ResolveRoleProfile(ctx, q)
		if err != nil || got.Status != "blocked" {
			t.Fatalf("cross project profile %v %v", got, err)
		}
	}
	if DigestRoleProfile(RoleUseProfile{EmployeeID: "one"}) == DigestRoleProfile(RoleUseProfile{EmployeeID: "two"}) {
		t.Fatal("employee absent from profile fingerprint")
	}
}

func TestPostgresParticipantEmployeeSlots(t *testing.T) {
	h := newHarness(t)
	root := h.openFusion("employee-slots", "employee-turn")
	first := h.addTarget("ws-1", root.ConversationID, "slot-one", "same-role")
	for index, id := range []string{"employee-one", "employee-two"} {
		profile := RoleUseProfile{OwnerUserID: first.OwnerUserID, OrganizationID: first.OrganizationID, WorkspaceID: first.WorkspaceID, AgentID: first.AgentID, ReleaseID: first.ReleaseID, EmployeeID: id, CapabilityDigest: "cap-" + id, ProfileDigest: "profile-" + id}
		if _, err := h.repo.SaveRoleProfile(h.ctx, profile); err != nil {
			t.Fatal(err)
		}
		q := ProfileQuery{OwnerUserID: first.OwnerUserID, WorkspaceID: first.WorkspaceID, AgentID: first.AgentID, FrozenDigest: profile.ProfileDigest}
		found, err := h.repo.EmployeeForProfile(h.ctx, q)
		if err != nil || found != id {
			t.Fatalf("frozen employee %s %v", found, err)
		}
		q.OwnerUserID = "other"
		if _, err = h.repo.EmployeeForProfile(h.ctx, q); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cross owner profile %v", err)
		}
		member := first
		member.SessionID = []string{"slot-one", "slot-two"}[index]
		member.ProfileDigest = profile.ProfileDigest
		tx, err := h.pool.Begin(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = insertParticipant(h.ctx, tx, root.ID, member); err != nil {
			_ = tx.Rollback(h.ctx)
			t.Fatalf("independent same-role slot %v", err)
		}
		if err = tx.Commit(h.ctx); err != nil {
			t.Fatal(err)
		}
	}
	members, err := h.repo.ListParticipants(h.ctx, root.ID)
	if err != nil || len(members) != 2 || members[0].EmployeeID == members[1].EmployeeID {
		t.Fatalf("persistent employee isolation %+v %v", members, err)
	}
	duplicate := first
	duplicate.SessionID = "slot-three"
	duplicate.ProfileDigest = "profile-employee-one"
	tx, err := h.pool.Begin(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertParticipant(h.ctx, tx, root.ID, duplicate); err == nil {
		t.Fatal("duplicate employee took a second current slot")
	}
	_ = tx.Rollback(h.ctx)
	forged := first
	forged.SessionID = "slot-forged"
	forged.ProfileDigest = "profile-employee-one"
	forged.EmployeeID = "employee-two"
	tx, err = h.pool.Begin(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertParticipant(h.ctx, tx, root.ID, forged); !errors.Is(err, ErrTargetMismatch) {
		t.Fatalf("forged employee %v", err)
	}
	_ = tx.Rollback(h.ctx)
	if err = h.repo.Migrate(h.ctx); err != nil {
		t.Fatalf("migration after two slots: %v", err)
	}
}
