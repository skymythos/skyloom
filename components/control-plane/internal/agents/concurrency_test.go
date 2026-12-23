package agentsservice

import (
	"errors"
	"fmt"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestConcurrencyInheritanceAndCeilings(t *testing.T) {
	for _, tc := range []struct{ workspace, ceiling, own, want int }{{8, 10, 0, 8}, {8, 3, 0, 3}, {8, 3, 2, 2}, {8, 3, 9, 3}} {
		if got := (ConcurrencySettings{WorkspaceLimit: tc.workspace, AutomationLimit: tc.ceiling}).flowLimit(tc.own); got != tc.want {
			t.Fatalf("%+v: got %d", tc, got)
		}
	}
}

func TestConcurrencySettingsPermissionsAndRevisions(t *testing.T) {
	store := coworkTestStore(t)
	s := &Service{Store: store}
	ops := iam.Principal{SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations}
	member := principal(iam.WorkspaceMember)
	defaults, err := s.GetConcurrency(t.Context(), member, "w")
	if err != nil || defaults.WorkspaceLimit != 4 || !defaults.Inherited || defaults.Revision != 0 {
		t.Fatal(defaults, err)
	}
	for _, scope := range []string{"", "other"} {
		if _, err = s.GetConcurrency(t.Context(), member, scope); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
	}
	if _, err = s.SaveConcurrency(t.Context(), member, defaults); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	invalid := defaults
	invalid.WorkspaceLimit = -1
	if _, err = s.SaveConcurrency(t.Context(), ops, invalid); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	platform, err := s.GetConcurrency(t.Context(), ops, "")
	if err != nil {
		t.Fatal(err)
	}
	platform.WorkspaceLimit, platform.AutomationLimit = 6, 8
	platform, err = s.SaveConcurrency(t.Context(), ops, platform)
	if err != nil {
		t.Fatal(err)
	}
	defaults.WorkspaceLimit = 8
	saved, err := s.SaveConcurrency(t.Context(), ops, defaults)
	if err != nil || saved.Revision != 1 || saved.Inherited || saved.DefaultLimit != 6 {
		t.Fatal(saved, err)
	}
	if _, err = s.SaveConcurrency(t.Context(), ops, defaults); !errors.Is(err, ErrConflict) {
		t.Fatal("stale create", err)
	}
	stale := saved
	saved.WorkspaceLimit = 2
	updated, err := s.SaveConcurrency(t.Context(), ops, saved)
	if err != nil || updated.Revision != 2 || updated.WorkspaceLimit != 2 {
		t.Fatal(updated, err)
	}
	if _, err = s.SaveConcurrency(t.Context(), ops, stale); !errors.Is(err, ErrConflict) {
		t.Fatal("stale update", err)
	}
	updated.WorkspaceLimit = 0
	inherited, err := s.SaveConcurrency(t.Context(), ops, updated)
	if err != nil || !inherited.Inherited || inherited.WorkspaceLimit != 6 {
		t.Fatal(inherited, err)
	}
	platform.WorkspaceLimit, platform.AutomationLimit = 3, 4
	if _, err = s.SaveConcurrency(t.Context(), ops, platform); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetConcurrency(t.Context(), ops, "w")
	if err != nil || got.WorkspaceLimit != 3 || got.AutomationLimit != 4 || !got.Inherited {
		t.Fatal(got, err)
	}
}

func TestConcurrencyMigrationPreservesLegacyFlowLimits(t *testing.T) {
	store := coworkTestStore(t)
	if _, err := store.Pool.Exec(t.Context(), `DELETE FROM automation_concurrency_settings; INSERT INTO automation_concurrency_settings VALUES('w',10,6,7)`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetConcurrency(t.Context(), "w")
	if err != nil || got.WorkspaceLimit != 6 || got.AutomationLimit != 6 || got.Revision != 7 {
		t.Fatal(got, err)
	}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, err := store.GetConcurrency(t.Context(), "w")
	if err != nil || again != got {
		t.Fatal(again, err)
	}
}

func TestTriggeredRunsInheritWorkspaceConcurrency(t *testing.T) {
	q := eventQueueFixture(t)
	publishWithPolicy(t, q, "parallel", &automation.Policy{WhenBusy: "skip"})
	subscribe(t, q, "a", "external", "request", "parallel")
	for i := range 4 {
		if route := webhookRoute(t, q, fmt.Sprintf("event-%d", i)); route.Status != "admitted" {
			t.Fatal(route)
		}
	}
	if route := webhookRoute(t, q, "at-limit"); route.Status != "skipped" {
		t.Fatal(route)
	}
}
