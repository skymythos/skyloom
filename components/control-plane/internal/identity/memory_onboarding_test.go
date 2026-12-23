package identity_test

import (
	"context"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

func TestMemoryOnboardingTransactionCommitAndRollback(t *testing.T) {
	repository, service, principal := onboardingFixture(t)
	initial := identity.AccountOnboarding{UserID: principal.SubjectID, Version: 1, SetupCompleted: true}
	if err := repository.WithTx(t.Context(), func(tx identity.Repository) error {
		if _, err := tx.SaveAccountOnboarding(t.Context(), initial, 0); err != nil {
			return err
		}
		saved, err := tx.GetAccountOnboarding(t.Context(), principal.SubjectID)
		if err == nil && saved.Revision != 1 {
			t.Fatalf("transaction revision=%d", saved.Revision)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("rollback")
	if err := repository.WithTx(t.Context(), func(tx identity.Repository) error {
		current, err := tx.GetAccountOnboarding(t.Context(), principal.SubjectID)
		if err != nil {
			return err
		}
		current.TourCompleted = true
		if _, err := tx.SaveAccountOnboarding(t.Context(), current, 1); err != nil {
			return err
		}
		return injected
	}); !errors.Is(err, injected) {
		t.Fatalf("transaction err=%v", err)
	}
	current, err := service.GetAccountOnboarding(t.Context(), principal)
	if err != nil || current.Revision != 1 || current.TourCompleted {
		t.Fatalf("rollback=%#v err=%v", current, err)
	}
}

func TestMemoryOnboardingCancellationAndCASPreserveRecord(t *testing.T) {
	repository, _, principal := onboardingFixture(t)
	value := identity.AccountOnboarding{UserID: principal.SubjectID, Version: 1, SetupCompleted: true}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := repository.SaveAccountOnboarding(ctx, value, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled save err=%v", err)
	}
	if _, err := repository.GetAccountOnboarding(ctx, principal.SubjectID); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled get err=%v", err)
	}
	if _, err := repository.GetAccountOnboarding(t.Context(), principal.SubjectID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("canceled save created a record: %v", err)
	}
	if _, err := repository.SaveAccountOnboarding(t.Context(), value, 1); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("missing record CAS err=%v", err)
	}
}
