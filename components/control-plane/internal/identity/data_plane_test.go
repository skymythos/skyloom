package identity_test

import (
	"encoding/json"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"strings"
	"testing"
)

func TestDataPlanePasswordVerificationAndSnapshotReflectLiveAuthority(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}

	dpIdentity, err := service.VerifyPasswordForDataPlane(t.Context(), " ADMIN@example.com ", "correct horse battery staple")
	if err != nil || dpIdentity.Subject != user.ID || dpIdentity.PlatformRole != identity.PlatformRoleAdmin || dpIdentity.Status != identity.UserActive {
		t.Fatalf("VerifyPasswordForDataPlane() = %#v, %v", dpIdentity, err)
	}
	if repository.SessionCount() != 0 {
		t.Fatalf("data-plane verification created %d Fusion sessions", repository.SessionCount())
	}

	first, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil || len(first.Users) != 1 || first.Revision == "" || first.Users[0].Revision == "" {
		t.Fatalf("DataPlaneIdentitySnapshot() = %#v, %v", first, err)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"password", "argon2", "session"} {
		if strings.Contains(strings.ToLower(string(raw)), forbidden) {
			t.Fatalf("snapshot leaks forbidden material %q: %s", forbidden, raw)
		}
	}

	if err = repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: user.ID, Role: identity.PlatformRoleOperations, CreatedAt: identity.Now(service).UTC()}); err != nil {
		t.Fatal(err)
	}
	second, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil || second.Revision == first.Revision || second.Users[0].Revision == first.Users[0].Revision || second.Users[0].PlatformRole != identity.PlatformRoleOperations {
		t.Fatalf("operations snapshot = %#v, %v", second, err)
	}

	stored, err := repository.FindUserByID(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Status = identity.UserSuspended
	stored.UpdatedAt = identity.Now(service).UTC()
	if _, err = repository.SaveUser(t.Context(), stored, stored.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = service.VerifyPasswordForDataPlane(t.Context(), stored.Email, "correct horse battery staple"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("suspended verification error = %v", err)
	}
	third, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil || third.Revision == second.Revision || third.Users[0].Status != identity.UserSuspended {
		t.Fatalf("suspended snapshot = %#v, %v", third, err)
	}
}
