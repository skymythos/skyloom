package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
	"time"
)

func TestAccountProfilePersistsPreferencesAndUpdatesPrincipalName(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	now := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	user := identity.User{ID: "00000000-0000-4000-8000-000000000030", Email: "member@example.com", DisplayName: "Old Name", Status: identity.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	identity.SetNow(service, func() time.Time { return now.Add(time.Hour) })
	principal := identity.Principal{SubjectID: user.ID}
	initial, err := service.GetAccountProfile(t.Context(), principal)
	if err != nil || initial.Revision != 0 || initial.UserRevision != 1 || !initial.TaskNotifications {
		t.Fatalf("initial = %#v, %v", initial, err)
	}
	initial.DisplayName, initial.Department, initial.Language, initial.Theme = "New Name", "Platform", "en", "dark"
	saved, err := service.SaveAccountProfile(t.Context(), principal, identity.SaveAccountProfileInput{Profile: initial, ExpectedRevision: 0, ExpectedUserRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 1 || saved.UserRevision != 2 || saved.DisplayName != "New Name" {
		t.Fatalf("saved = %#v", saved)
	}
	resolved, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || resolved.DisplayName != "New Name" {
		t.Fatalf("principal = %#v, %v", resolved, err)
	}
}

func TestAccountCloneTimeoutPreservesOmittedAndResets(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	now := time.Now().UTC()
	for _, id := range []string{"user-a", "user-b"} {
		if err := repo.CreateUser(t.Context(), identity.User{ID: id, Email: id + "@example.com", DisplayName: id, Status: identity.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	svc := identity.NewService(repo)
	p := identity.Principal{SubjectID: "user-a"}
	profile, err := svc.GetAccountProfile(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	minutes := 45
	saved, err := svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: profile, GitCloneTimeoutMinutes: &minutes, ExpectedUserRevision: 1})
	if err != nil || saved.GitCloneTimeoutMinutes != 45 {
		t.Fatalf("save=%+v err=%v", saved, err)
	}
	other, err := svc.GetAccountProfile(t.Context(), identity.Principal{SubjectID: "user-b"})
	if err != nil || other.GitCloneTimeoutMinutes != 0 {
		t.Fatalf("other=%+v err=%v", other, err)
	}
	old := saved
	old.GitCloneTimeoutMinutes = 0 // An old client cannot send the new field.
	saved, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: old, ExpectedRevision: saved.Revision, ExpectedUserRevision: saved.UserRevision})
	if err != nil || saved.GitCloneTimeoutMinutes != 45 {
		t.Fatalf("omitted=%+v err=%v", saved, err)
	}
	for _, invalid := range []int{-1, 1441} {
		if _, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: saved, GitCloneTimeoutMinutes: &invalid, ExpectedRevision: saved.Revision, ExpectedUserRevision: saved.UserRevision}); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid %d: %v", invalid, err)
		}
	}
	zero := 0
	if _, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: saved, GitCloneTimeoutMinutes: &zero, ExpectedRevision: saved.Revision - 1, ExpectedUserRevision: saved.UserRevision}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("conflict=%v", err)
	}
	current, err := svc.GetAccountProfile(t.Context(), p)
	if err != nil || current.GitCloneTimeoutMinutes != 45 || current.UserRevision != saved.UserRevision {
		t.Fatalf("rollback=%+v err=%v", current, err)
	}
	saved, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: current, GitCloneTimeoutMinutes: &zero, ExpectedRevision: current.Revision, ExpectedUserRevision: current.UserRevision})
	if err != nil || saved.GitCloneTimeoutMinutes != 0 {
		t.Fatalf("reset=%+v err=%v", saved, err)
	}
}

func TestAccountChatDetailModePreservesOmittedAndValidates(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	now := time.Now().UTC()
	for _, id := range []string{"user-a", "user-b"} {
		if err := repo.CreateUser(t.Context(), identity.User{ID: id, Email: id + "@example.com", DisplayName: id, Status: identity.UserActive, Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	svc := identity.NewService(repo)
	p := identity.Principal{SubjectID: "user-a"}
	profile, err := svc.GetAccountProfile(t.Context(), p)
	if err != nil || profile.ChatDetailMode != identity.ChatDetailModeVerbose {
		t.Fatalf("initial=%+v err=%v", profile, err)
	}
	defaultMode := identity.ChatDetailModeDefault
	saved, err := svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: profile, ChatDetailMode: &defaultMode, ExpectedUserRevision: 1})
	if err != nil || saved.ChatDetailMode != identity.ChatDetailModeDefault {
		t.Fatalf("save=%+v err=%v", saved, err)
	}
	other, err := svc.GetAccountProfile(t.Context(), identity.Principal{SubjectID: "user-b"})
	if err != nil || other.ChatDetailMode != identity.ChatDetailModeVerbose {
		t.Fatalf("other=%+v err=%v", other, err)
	}
	omitted := saved
	omitted.ChatDetailMode = "" // Old client omits chatDetailMode.
	saved, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: omitted, ExpectedRevision: saved.Revision, ExpectedUserRevision: saved.UserRevision})
	if err != nil || saved.ChatDetailMode != identity.ChatDetailModeDefault {
		t.Fatalf("omitted=%+v err=%v", saved, err)
	}
	invalid := "compact"
	if _, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: saved, ChatDetailMode: &invalid, ExpectedRevision: saved.Revision, ExpectedUserRevision: saved.UserRevision}); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("invalid=%v", err)
	}
	verbose := identity.ChatDetailModeVerbose
	if _, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: saved, ChatDetailMode: &verbose, ExpectedRevision: saved.Revision - 1, ExpectedUserRevision: saved.UserRevision}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("conflict=%v", err)
	}
	current, err := svc.GetAccountProfile(t.Context(), p)
	if err != nil || current.ChatDetailMode != identity.ChatDetailModeDefault || current.UserRevision != saved.UserRevision {
		t.Fatalf("rollback=%+v err=%v", current, err)
	}
	saved, err = svc.SaveAccountProfile(t.Context(), p, identity.SaveAccountProfileInput{Profile: current, ChatDetailMode: &verbose, ExpectedRevision: current.Revision, ExpectedUserRevision: current.UserRevision})
	if err != nil || saved.ChatDetailMode != identity.ChatDetailModeVerbose {
		t.Fatalf("reset=%+v err=%v", saved, err)
	}
}
