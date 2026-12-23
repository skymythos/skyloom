package llmgateway

import (
	"context"
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func personalCredentialRegistry(t *testing.T) (*Registry, context.Context) {
	t.Helper()
	r := fileRegistry(t)
	saveFrozenGateway(t, r)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err := r.SetCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-first"}); err != nil {
		t.Fatal(err)
	}
	return r, ctx
}

func TestPersonalCredentialRevisionsRemainUserOwnedAfterReload(t *testing.T) {
	r, ctx := personalCredentialRegistry(t)
	if _, err := r.SetCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	repo, err := NewFileRepository(r.repository.(*FileRepository).path)
	if err != nil {
		t.Fatal(err)
	}
	r = NewService(repo, r.keys)
	for revision, want := range map[uint64]string{1: "personal-first", 2: "personal-second"} {
		got, err := r.ResolveUserCredential(ctx, "user-a", "apigo", revision)
		if err != nil || got != want {
			t.Fatalf("revision %d not retained: %v", revision, err)
		}
	}
	statuses, err := r.StatusCurrent(ctx, "apigo")
	if err != nil || len(statuses) != 1 || statuses[0].Revision != 2 {
		t.Fatalf("history leaked into current status: %+v, %v", statuses, err)
	}
	if _, err = r.SetPlatform(frozenAdmin(t), SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.DeleteCurrent(ctx, DeleteCredentialRequest{GatewayID: "apigo", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ResolveUserCredential(ctx, "user-a", "apigo", 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted personal credential inherited another source: %v", err)
	}
}

func TestPersonalCredentialRejectsWrongOwnerAndMissingVersions(t *testing.T) {
	r, ctx := personalCredentialRegistry(t)
	cases := []struct {
		ctx           context.Context
		user, gateway string
		revision      uint64
		want          error
	}{
		{t.Context(), "user-a", "apigo", 1, ErrForbidden},
		{ctx, "user-b", "apigo", 1, ErrForbidden},
		{ctx, "user-a", "bad gateway", 1, ErrInvalid},
		{ctx, "user-a", "apigo", 0, ErrInvalid},
		{ctx, "user-a", "apigo", 99, ErrSecretUnavailable},
		{ctx, "user-a", "missing", 1, ErrSecretUnavailable},
	}
	for _, tc := range cases {
		if _, err := r.ResolveUserCredential(tc.ctx, tc.user, tc.gateway, tc.revision); !errors.Is(err, tc.want) {
			t.Errorf("owner=%s gateway=%s revision=%d: %v", tc.user, tc.gateway, tc.revision, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.repository.GetCredentialRevision(canceled, "user-a", "apigo", 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("repository cancellation hidden: %v", err)
	}
	statuses, err := r.StatusWorkspace(frozenAdmin(t), frozenWorkspace, "apigo")
	if err != nil || len(statuses) != 1 || statuses[0].Configured || statuses[0].Source != CredentialSourceUnknown {
		t.Fatalf("missing Workspace key shown as inherited: %+v, %v", statuses, err)
	}
}

func TestPersonalCredentialCorruptionCannotUsePlatform(t *testing.T) {
	for _, wrappedKey := range []bool{true, false} {
		r, ctx := personalCredentialRegistry(t)
		repo := r.repository.(*FileRepository)
		key := credentialRevisionKey("user-a", "apigo", 1)
		value := repo.credentials[key]
		if wrappedKey {
			value.WrappedDEK = "broken"
		} else {
			value.Ciphertext = "broken"
		}
		repo.credentials[key] = value
		if _, err := r.ResolveUserCredential(ctx, "user-a", "apigo", 1); !errors.Is(err, ErrSecretUnavailable) {
			t.Fatalf("corrupt key accepted: %v", err)
		}
	}
}
