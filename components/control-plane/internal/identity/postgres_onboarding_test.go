package identity_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresAccountOnboardingRoundTripAndMigration(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	user := identity.User{ID: "00000000-0000-4000-8000-000000000074", Email: "onboarding-db@example.com", DisplayName: "Owner", Status: identity.UserActive}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	principal := identity.Principal{SubjectID: user.ID}
	initial, err := service.GetAccountOnboarding(t.Context(), principal)
	if err != nil || initial.Revision != 0 || initial.Version != 1 {
		t.Fatalf("default=%#v err=%v", initial, err)
	}
	first, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup"})
	if err != nil || first.Revision != 1 {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	if _, err := repository.SaveAccountOnboarding(t.Context(), first, 0); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("concurrent insert err=%v", err)
	}
	second, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "dismiss-tour", ExpectedRevision: 1})
	if err != nil || second.Revision != 2 || !second.TourDismissed {
		t.Fatalf("second=%#v err=%v", second, err)
	}
	if _, err := repository.SaveAccountOnboarding(t.Context(), first, 1); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale update err=%v", err)
	}
	profile, err := service.GetAccountProfile(t.Context(), principal)
	if err != nil || profile.ChatDetailMode != identity.ChatDetailModeVerbose {
		t.Fatalf("profile=%#v err=%v", profile, err)
	}
	minutes := 45
	defaultMode := identity.ChatDetailModeDefault
	if _, err := service.SaveAccountProfile(t.Context(), principal, identity.SaveAccountProfileInput{Profile: profile, ChatDetailMode: &defaultMode, GitCloneTimeoutMinutes: &minutes, ExpectedUserRevision: profile.UserRevision}); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migration: %v", err)
	}
	persisted, err := identity.NewPostgresRepository(pool).GetAccountProfile(t.Context(), user.ID)
	if err != nil || persisted.GitCloneTimeoutMinutes != 45 || persisted.ChatDetailMode != identity.ChatDetailModeDefault {
		t.Fatalf("profile=%#v err=%v", persisted, err)
	}
	reloaded, err := identity.NewPostgresRepository(pool).GetAccountOnboarding(t.Context(), user.ID)
	if err != nil || reloaded != second {
		t.Fatalf("reloaded=%#v err=%v", reloaded, err)
	}
	for _, statement := range []string{
		"UPDATE account_onboarding SET version=2 WHERE user_id=$1",
		"UPDATE account_onboarding SET setup_completed=false WHERE user_id=$1",
		"UPDATE account_profiles SET chat_detail_mode='invalid' WHERE user_id=$1",
	} {
		if _, err := pool.Exec(t.Context(), statement, user.ID); err == nil {
			t.Fatalf("database accepted invalid state: %s", statement)
		}
	}
}
