package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"strings"
	"testing"
	"time"
)

func TestPersonalInstructionsMemoryContract(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	now := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	for _, user := range []identity.User{
		{ID: "00000000-0000-4000-8000-000000000031", Email: "one@example.com", Status: identity.UserActive, UpdatedAt: now},
		{ID: "00000000-0000-4000-8000-000000000032", Email: "two@example.com", Status: identity.UserActive, UpdatedAt: now},
	} {
		if err := repository.CreateUser(t.Context(), user); err != nil {
			t.Fatal(err)
		}
	}
	service := identity.NewService(repository)
	identity.SetNow(service, func() time.Time { return now })
	one := identity.Principal{SubjectID: "00000000-0000-4000-8000-000000000031"}
	two := identity.Principal{SubjectID: "00000000-0000-4000-8000-000000000032"}
	initial, err := service.GetPersonalInstructions(t.Context(), one)
	if err != nil || initial.UserID != one.SubjectID || initial.Revision != 0 || initial.Text != "" || initial.Enabled {
		t.Fatalf("initial=%#v err=%v", initial, err)
	}
	first, err := service.SavePersonalInstructions(t.Context(), one, identity.SavePersonalInstructionsInput{Text: strings.Repeat("界", 6000), Enabled: true})
	if err != nil || first.Revision != 1 || first.UpdatedAt != now {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	if _, err := service.SavePersonalInstructions(t.Context(), one, identity.SavePersonalInstructionsInput{Text: strings.Repeat("界", 6001), ExpectedRevision: 1}); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("over limit err=%v", err)
	}
	if _, err := service.SavePersonalInstructions(t.Context(), one, identity.SavePersonalInstructionsInput{Text: "stale", ExpectedRevision: 0}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale err=%v", err)
	}
	second, err := service.SavePersonalInstructions(t.Context(), one, identity.SavePersonalInstructionsInput{Text: "", Enabled: true, ExpectedRevision: 1})
	if err != nil || second.Revision != 2 || second.Text != "" || !second.Enabled {
		t.Fatalf("empty=%#v err=%v", second, err)
	}
	// 恢复旧版本仍提交新 revision，旧记录不被修改。
	restored, err := service.SavePersonalInstructions(t.Context(), one, identity.SavePersonalInstructionsInput{Text: first.Text, Enabled: first.Enabled, ExpectedRevision: 2})
	if err != nil || restored.Revision != 3 {
		t.Fatalf("restored=%#v err=%v", restored, err)
	}
	history, err := service.ListPersonalInstructionVersions(t.Context(), one)
	if err != nil || len(history) != 3 || history[0].Revision != 3 || history[1].Revision != 2 || history[2].Revision != 1 {
		t.Fatalf("history=%#v err=%v", history, err)
	}
	other, err := service.GetPersonalInstructions(t.Context(), two)
	if err != nil || other.Revision != 0 {
		t.Fatalf("cross-user visibility=%#v err=%v", other, err)
	}
	if _, err := service.GetPersonalInstructions(t.Context(), identity.Principal{SubjectID: "missing"}); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
	if _, err := service.SavePersonalInstructions(t.Context(), identity.Principal{}, identity.SavePersonalInstructionsInput{}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("anonymous err=%v", err)
	}
	user, err := repository.FindUserByID(t.Context(), one.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	user.Status = identity.UserSuspended
	if _, err := repository.SaveUser(t.Context(), user, user.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListPersonalInstructionVersions(t.Context(), one); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("suspended history err=%v", err)
	}
}

func TestPersonalInstructionHistoryIsBoundedAndDescending(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	user := identity.User{ID: "00000000-0000-4000-8000-000000000033", Email: "many@example.com", Status: identity.UserActive}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	principal := identity.Principal{SubjectID: user.ID}
	for revision := uint64(0); revision < 52; revision++ {
		if _, err := service.SavePersonalInstructions(t.Context(), principal, identity.SavePersonalInstructionsInput{Text: "text", ExpectedRevision: revision}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := service.ListPersonalInstructionVersions(t.Context(), principal)
	if err != nil || len(items) != 50 || items[0].Revision != 52 || items[49].Revision != 3 {
		t.Fatalf("bounded history=%#v err=%v", items, err)
	}
}
