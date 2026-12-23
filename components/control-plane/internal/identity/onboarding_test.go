package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"math"
	"testing"
	"time"
)

func onboardingFixture(t *testing.T) (*identitytest.MemoryRepository, *identity.Service, identity.Principal) {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	user := identity.User{ID: "00000000-0000-4000-8000-000000000071", Email: "onboarding@example.com", DisplayName: "Owner", Status: identity.UserActive, Revision: 1}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	return repository, identity.NewService(repository), identity.Principal{SubjectID: user.ID}
}

func TestAccountOnboardingDefaultAndOwnerIsolation(t *testing.T) {
	repository, service, principal := onboardingFixture(t)
	initial, err := service.GetAccountOnboarding(t.Context(), principal)
	if err != nil || initial != (identity.AccountOnboarding{UserID: principal.SubjectID, Version: 1}) {
		t.Fatalf("initial=%#v err=%v", initial, err)
	}
	other := identity.User{ID: "00000000-0000-4000-8000-000000000072", Email: "other@example.com", Status: identity.UserActive}
	if err := repository.CreateUser(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup"}); err != nil {
		t.Fatal(err)
	}
	isolated, err := service.GetAccountOnboarding(t.Context(), identity.Principal{SubjectID: other.ID})
	if err != nil || isolated.SetupCompleted || isolated.Revision != 0 {
		t.Fatalf("isolated=%#v err=%v", isolated, err)
	}
	if _, err := service.GetAccountOnboarding(t.Context(), identity.Principal{}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("anonymous err=%v", err)
	}
	if _, err := service.GetAccountOnboarding(t.Context(), identity.Principal{SubjectID: "missing"}); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
}

func TestAccountOnboardingSequenceCASAndRepeatedActions(t *testing.T) {
	_, service, principal := onboardingFixture(t)
	for _, action := range []string{"complete-tour", "dismiss-tour", "", "unknown"} {
		if _, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: action}); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("%q before setup err=%v", action, err)
		}
	}
	first, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup"})
	if err != nil || first.Revision != 1 || !first.SetupCompleted || first.TourCompleted || first.TourDismissed {
		t.Fatalf("setup=%#v err=%v", first, err)
	}
	for index, action := range []string{"dismiss-tour", "complete-tour"} {
		saved, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: action, ExpectedRevision: uint64(index + 1)})
		if err != nil || saved.Revision != uint64(index+2) {
			t.Fatalf("%s=%#v err=%v", action, saved, err)
		}
	}
	repeated, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-tour", ExpectedRevision: 3})
	if err != nil || repeated.Revision != 3 || !repeated.TourCompleted || !repeated.TourDismissed {
		t.Fatalf("repeated=%#v err=%v", repeated, err)
	}
	if _, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-tour", ExpectedRevision: 2}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale repeated err=%v", err)
	}
	if _, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup", ExpectedRevision: math.MaxUint64}); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("overflow err=%v", err)
	}
	if _, err := identity.AdvanceOnboarding(identity.AccountOnboarding{Version: 2}, "complete-setup"); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("unsupported version err=%v", err)
	}
}

func TestAccountOnboardingDoesNotChangeProfileOrUserRevision(t *testing.T) {
	_, service, principal := onboardingFixture(t)
	before, err := service.GetAccountProfile(t.Context(), principal)
	if err != nil {
		t.Fatal(err)
	}
	onboarding, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup"})
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := service.GetAccountProfile(t.Context(), principal)
	if err != nil || unchanged != before {
		t.Fatalf("profile changed=%#v err=%v", unchanged, err)
	}
	before.Department = "Platform"
	if _, err := service.SaveAccountProfile(t.Context(), principal, identity.SaveAccountProfileInput{Profile: before, ExpectedUserRevision: before.UserRevision}); err != nil {
		t.Fatal(err)
	}
	after, err := service.GetAccountOnboarding(t.Context(), principal)
	if err != nil || after != onboarding {
		t.Fatalf("onboarding after profile save=%#v err=%v", after, err)
	}
}

func TestAccountOnboardingRejectsInactiveAndServiceUsers(t *testing.T) {
	repository, service, principal := onboardingFixture(t)
	for _, user := range []identity.User{
		{ID: "suspended", Email: "suspended@example.com", Status: identity.UserSuspended},
		{ID: "service", Email: "service@example.com", Status: identity.UserActive, Kind: identity.UserKindService},
	} {
		if err := repository.CreateUser(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if _, err := service.SaveAccountOnboarding(t.Context(), identity.Principal{SubjectID: user.ID}, identity.SaveAccountOnboardingInput{Action: "complete-setup"}); !errors.Is(err, identity.ErrForbidden) {
			t.Fatalf("%s err=%v", user.ID, err)
		}
	}
	identity.SetNow(service, func() time.Time { return time.Time{} })
	if _, err := service.SaveAccountOnboarding(t.Context(), principal, identity.SaveAccountOnboardingInput{Action: "complete-setup", ExpectedRevision: 1}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("missing record CAS err=%v", err)
	}
}
