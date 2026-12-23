package identity_test

import (
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresLinkedIdentityResolvesOnlyActiveOrganizationMember(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	u, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	link := identity.IdentityLink{OrganizationID: identity.DefaultOrganizationID, ConnectionID: identity.DefaultOrganizationID + ":lark", Provider: "lark", ExternalTenantID: "tenant", Issuer: "https://open.feishu.cn", Subject: "ou_me", UserID: u.ID, Status: "active", CreatedAt: time.Now()}
	if err := repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	got, err := service.LinkedIdentity(t.Context(), link.OrganizationID, link.Provider, u.ID)
	if err != nil || got.Subject != "ou_me" {
		t.Fatal(got, err)
	}
	if _, err := service.LinkedIdentity(t.Context(), link.OrganizationID, "another-provider", u.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE identity_links SET status='inactive',deactivated_at=now() WHERE user_id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LinkedIdentity(t.Context(), link.OrganizationID, link.Provider, u.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatal("revoked link accepted", err)
	}
}
