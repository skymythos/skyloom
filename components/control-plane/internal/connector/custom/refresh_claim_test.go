package customconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type controlledRefresh struct {
	customconnector.OAuthExchanger
	started chan struct{}
	resume  chan struct{}
	calls   atomic.Int32
	err     error
}

func (e *controlledRefresh) Refresh(ctx context.Context, _ customconnector.Connector, _, _, _ string) (customconnector.TokenGrant, error) {
	if e.calls.Add(1) != 1 {
		return customconnector.TokenGrant{}, errors.New("rotating refresh token replayed")
	}
	close(e.started)
	select {
	case <-e.resume:
	case <-ctx.Done():
		return customconnector.TokenGrant{}, ctx.Err()
	}
	return customconnector.TokenGrant{AccessToken: "fresh-access", RefreshToken: "fresh-refresh", ExpiresAt: new(time.Now().Add(time.Hour)), Scopes: []string{"read"}}, e.err
}

func expireCustomGrant(t *testing.T, s *customconnector.ServiceImpl, p iam.Principal) customconnector.AuthorizationRecord {
	t.Helper()
	a, err := customconnector.GetRepository(s).GetAuthorization(t.Context(), p.SubjectID, "workspace-a", "internal-sso")
	if err != nil {
		t.Fatal(err)
	}
	grant := customconnector.TokenGrant{AccessToken: "old-access", RefreshToken: "one-use-refresh", ExpiresAt: new(customconnector.Now(s).Add(-time.Hour)), Scopes: []string{"read"}}
	raw, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := customconnector.GetCipher(s).Wrap(t.Context(), raw, customconnector.CredentialAAD(p.SubjectID, a.WorkspaceID, a.ConnectorID, a.Revision+1))
	if err != nil {
		t.Fatal(err)
	}
	a.Token = customconnector.TokenEnvelope{KeyVersion: customconnector.GetCipher(s).Version(), Ciphertext: ciphertext}
	a.ExpiresAt = grant.ExpiresAt
	a, err = customconnector.GetRepository(s).SaveAuthorization(t.Context(), a, a.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRefreshPreservesOptionalScopeAndRefreshToken(t *testing.T) {
	svc, repo, owner := authorizedFixture(t)
	s := svc.(*customconnector.ServiceImpl)
	statuses, err := svc.Status(t.Context(), owner, "workspace-a")
	if err != nil || len(statuses[0].GrantedScopes) != 1 || statuses[0].GrantedScopes[0] != "read" {
		t.Fatal("initial OAuth response omitted scope and lost requested scopes", err)
	}
	expireCustomGrant(t, s, owner)
	customconnector.SetExchanger(s, &fakeExchanger{grant: customconnector.TokenGrant{AccessToken: "new-access", ExpiresAt: new(customconnector.Now(s).Add(time.Hour))}})
	if _, _, err = svc.ResolveSelected(iam.WithPrincipal(t.Context(), owner), owner.SubjectID, "workspace-a", "internal-sso"); err != nil {
		t.Fatal(err)
	}
	a, err := repo.GetAuthorization(t.Context(), owner.SubjectID, "workspace-a", "internal-sso")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := customconnector.UnwrapGrant(t.Context(), s, a)
	if err != nil || len(grant.Scopes) != 1 || grant.Scopes[0] != "read" || grant.RefreshToken != "one-use-refresh" {
		t.Fatal("optional refresh fields discarded existing authorization", err)
	}
}

func TestConcurrentOAuthRefreshNeverReplaysRotatingToken(t *testing.T) {
	svc, _, owner := authorizedFixture(t)
	s := svc.(*customconnector.ServiceImpl)
	expireCustomGrant(t, s, owner)
	e := &controlledRefresh{started: make(chan struct{}), resume: make(chan struct{})}
	customconnector.SetExchanger(s, e)
	ctx := iam.WithPrincipal(t.Context(), owner)
	finished := make(chan error, 1)
	go func() {
		_, _, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso")
		finished <- err
	}()
	<-e.started
	if _, _, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso"); !errors.Is(err, customconnector.ErrProvider) {
		t.Fatal("concurrent refresh did not wait for current claim", err)
	}
	close(e.resume)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	_, material, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso")
	if err != nil || string(material["INTERNAL_TOKEN"]) != "fresh-access" || e.calls.Load() != 1 {
		t.Fatal("fresh credential was not reused", err)
	}
}

func TestRefreshFailureAndLostClaimRequireReauthorization(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "ambiguous response", true: "expired claim"}[lost], func(t *testing.T) {
			svc, repo, owner := authorizedFixture(t)
			s := svc.(*customconnector.ServiceImpl)
			a := expireCustomGrant(t, s, owner)
			e := &controlledRefresh{started: make(chan struct{}), resume: make(chan struct{}), err: customconnector.ErrProvider}
			close(e.resume)
			customconnector.SetExchanger(s, e)
			if lost {
				if ok, err := repo.ClaimRefresh(t.Context(), a, customconnector.Now(s).Add(-time.Minute)); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			ctx := iam.WithPrincipal(t.Context(), owner)
			if _, _, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso"); err == nil {
				t.Fatal("uncertain refresh accepted")
			}
			if _, _, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso"); !errors.Is(err, customconnector.ErrAuthorization) {
				t.Fatal("consumed refresh token was replayed", err)
			}
			if want := int32(1); lost {
				if e.calls.Load() != 0 {
					t.Fatal("lost claim caused a refresh request")
				}
			} else if e.calls.Load() != want {
				t.Fatal("refresh retried an uncertain token")
			}
		})
	}
}

func TestRevocationDuringOAuthRefreshCannotRestoreGrant(t *testing.T) {
	svc, repo, owner := authorizedFixture(t)
	s := svc.(*customconnector.ServiceImpl)
	a := expireCustomGrant(t, s, owner)
	e := &controlledRefresh{started: make(chan struct{}), resume: make(chan struct{})}
	customconnector.SetExchanger(s, e)
	ctx := iam.WithPrincipal(t.Context(), owner)
	finished := make(chan error, 1)
	go func() {
		_, _, err := s.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso")
		finished <- err
	}()
	<-e.started
	if _, err := svc.Revoke(ctx, owner, "workspace-a", "internal-sso", a.Revision); err != nil {
		t.Fatal(err)
	}
	close(e.resume)
	if err := <-finished; err == nil {
		t.Fatal("revoked authorization was restored")
	}
	current, err := repo.GetAuthorization(ctx, owner.SubjectID, "workspace-a", "internal-sso")
	if err != nil || current.Configured || current.Token.Ciphertext != "" {
		t.Fatal("revocation was overwritten", err)
	}
}
