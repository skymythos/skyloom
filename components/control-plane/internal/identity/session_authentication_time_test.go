package identity_test

import (
	"crypto/sha256"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
	"time"
)

func TestSessionAuthenticationTimeDoesNotRefreshOrInventAuthentication(t *testing.T) {
	f := newPasswordFixture(t)
	hash := sha256.Sum256([]byte(f.session.Token))
	original, err := f.repo.FindSessionByTokenHash(t.Context(), hash[:])
	if err != nil {
		t.Fatal(err)
	}
	identity.SetNow(f.identity, func() time.Time { return original.CreatedAt.Add(time.Hour) })
	got, err := f.identity.SessionAuthenticationTime(t.Context(), f.session.Token)
	if err != nil || !got.Equal(original.CreatedAt) {
		t.Fatalf("original authentication time lost: %v %v", got, err)
	}
	after, err := f.repo.FindSessionByTokenHash(t.Context(), hash[:])
	if err != nil {
		t.Fatal(err)
	}
	if !after.LastSeenAt.Equal(original.LastSeenAt) || !after.IdleExpires.Equal(original.IdleExpires) {
		t.Fatal("OIDC time lookup extended browser session")
	}
	if err = f.repo.RevokeSession(t.Context(), original.ID, hash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = f.identity.SessionAuthenticationTime(t.Context(), f.session.Token); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("revoked session accepted: %v", err)
	}
	if _, err = f.identity.SessionAuthenticationTime(t.Context(), "unknown"); err == nil {
		t.Fatal("unknown session received auth_time")
	}
}
