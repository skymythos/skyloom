package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type callbackLoginIssuer struct{ calls atomic.Int32 }

func (i *callbackLoginIssuer) IssueExternalLogin(ctx context.Context, identity enterpriseconnector.ExternalIdentity) (enterpriseconnector.LoginOutcome, error) {
	i.calls.Add(1)
	return (fakeIssuer{}).IssueExternalLogin(ctx, identity)
}

func TestUnifiedCallbackUsesStoredPurposeAndConsumesStateOnce(t *testing.T) {
	for _, provider := range []string{"lark", "feishu", "slack"} {
		for _, purpose := range []enterpriseconnector.Purpose{enterpriseconnector.PurposeLogin, enterpriseconnector.PurposeContentGrant} {
			t.Run(provider+"/"+string(purpose), func(t *testing.T) {
				connector := newTestService(t, &fakeProvider{id: provider})
				issuer := &callbackLoginIssuer{}
				connector.(*enterpriseconnector.ServiceImpl).SetIssuerForTest(issuer)
				principal := enterpriseconnector.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"w1"}}
				redirect, err := beginCallbackTest(t, connector, principal, provider, purpose)
				if err != nil {
					t.Fatal(err)
				}
				callback := enterpriseconnector.OAuthCallback{Provider: provider, State: stateFromURL(t, redirect.URL), Code: "code"}
				outcome, err := connector.FinishAuthorization(t.Context(), callback)
				if err != nil || outcome.Purpose != purpose {
					t.Fatalf("purpose=%s outcome=%+v err=%v", purpose, outcome, err)
				}
				connections, err := connector.ListConnections(t.Context(), principal, "w1")
				if err != nil {
					t.Fatal(err)
				}
				if purpose == enterpriseconnector.PurposeLogin {
					if outcome.Login.SessionToken == "" || outcome.Login.ReturnTo != "/return" || outcome.Connection.ID != "" || issuer.calls.Load() != 1 || len(connections) != 0 {
						t.Fatalf("login outcome=%+v issuer=%d connections=%+v", outcome, issuer.calls.Load(), connections)
					}
				} else if outcome.Login.SessionToken != "" || issuer.calls.Load() != 0 || len(connections) != 1 || outcome.Connection.ID != connections[0].ID || outcome.Connection.OwnerUserID != principal.SubjectID || outcome.Connection.WorkspaceID != "w1" || outcome.Connection.ReturnTo != "/return" {
					t.Fatalf("member outcome=%+v issuer=%d connections=%+v", outcome, issuer.calls.Load(), connections)
				}
				if _, err := connector.FinishAuthorization(t.Context(), callback); !errors.Is(err, enterpriseconnector.ErrAuthorizationExpired) {
					t.Fatalf("replayed callback must require a new authorization: %v", err)
				}
			})
		}
	}
}

func beginCallbackTest(t *testing.T, connector enterpriseconnector.Service, principal enterpriseconnector.Principal, provider string, purpose enterpriseconnector.Purpose) (enterpriseconnector.AuthorizationRedirect, error) {
	t.Helper()
	if purpose == enterpriseconnector.PurposeLogin {
		return connector.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: provider, ReturnTo: "/return"})
	}
	return connector.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: provider, WorkspaceID: "w1", ReturnTo: "/return"})
}

func TestUnifiedCallbackRejectsInvalidTransactionsWithoutSideEffects(t *testing.T) {
	for _, scenario := range []string{"wrong-provider", "expired", "unknown-state", "denied", "wrong-purpose", "unknown-purpose", "stale-config"} {
		t.Run(scenario, func(t *testing.T) {
			connector := newTestService(t, &fakeProvider{id: "lark"})
			s := connector.(*enterpriseconnector.ServiceImpl)
			issuer := &callbackLoginIssuer{}
			s.SetIssuerForTest(issuer)
			principal := enterpriseconnector.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"w1"}}
			redirect, err := beginCallbackTest(t, connector, principal, "lark", enterpriseconnector.PurposeContentGrant)
			if err != nil {
				t.Fatal(err)
			}
			callback := enterpriseconnector.OAuthCallback{Provider: "lark", State: stateFromURL(t, redirect.URL), Code: "code"}
			repository := s.GetRepositoryForTest().(*enterpriseconnectortest.MemoryRepository)
			switch scenario {
			case "wrong-provider":
				callback.Provider = "feishu"
			case "expired":
				repository.MutateAuthorizationsForTest(func(tx enterpriseconnector.AuthorizationTransaction) enterpriseconnector.AuthorizationTransaction {
					tx.ExpiresAt = s.NowForTest()
					return tx
				})
			case "unknown-state":
				callback.State = "unknown"
			case "denied":
				callback.Code, callback.Error = "", "access_denied"
			case "wrong-purpose":
				_, err = connector.FinishLogin(t.Context(), callback)
			case "unknown-purpose":
				repository.MutateAuthorizationsForTest(func(tx enterpriseconnector.AuthorizationTransaction) enterpriseconnector.AuthorizationTransaction {
					tx.Purpose = "unknown"
					return tx
				})
			case "stale-config":
				s.BumpProviderRevisionForTest()
			}
			if scenario != "wrong-purpose" {
				_, err = connector.FinishAuthorization(t.Context(), callback)
			}
			if !errors.Is(err, enterpriseconnector.ErrAuthorization) || issuer.calls.Load() != 0 || repository.ConnectionsCount() != 0 {
				t.Fatalf("error=%v issuer=%d connections=%d", err, issuer.calls.Load(), repository.ConnectionsCount())
			}
			switch scenario {
			case "expired", "unknown-state", "stale-config":
				if !errors.Is(err, enterpriseconnector.ErrAuthorizationExpired) {
					t.Fatalf("unavailable request must require a new authorization: %v", err)
				}
			case "denied":
				if !errors.Is(err, enterpriseconnector.ErrAuthorizationDenied) {
					t.Fatalf("provider denial must be distinguishable from expiry: %v", err)
				}
			}
		})
	}
}

func TestConfiguredProvidersUseOneCallbackForBothPurposes(t *testing.T) {
	for _, provider := range []string{"lark", "feishu", "slack"} {
		t.Run(provider, func(t *testing.T) {
			config := enterpriseconnector.ProviderCallbacks(enterpriseconnector.ProviderConfig{ID: provider, AppID: "app", ExternalTenantID: "tenant", PublicBaseURL: "https://fusion.example", LoginEnabled: true, ContentEnabled: true})
			runtime, err := enterpriseconnector.RuntimeForConfig(config, "secret", 1)
			if err != nil {
				t.Fatal(err)
			}
			want := "https://fusion.example/auth/enterprise/" + provider + "/callback"
			for _, purpose := range []enterpriseconnector.Purpose{enterpriseconnector.PurposeLogin, enterpriseconnector.PurposeContentGrant} {
				raw, err := runtime.ProviderForTest().AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: purpose, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: enterpriseconnector.ProviderRedirectURI(runtime.ProviderForTest(), purpose)})
				if err != nil {
					t.Fatal(err)
				}
				u, err := url.Parse(raw)
				if err != nil || u.Query().Get("redirect_uri") != want {
					t.Fatalf("purpose=%s redirect=%s error=%v", purpose, raw, err)
				}
			}
			public, err := json.Marshal(config)
			if err != nil || strings.Contains(string(public), "contentCallbackUrl") || strings.Contains(string(public), "/content/callback") {
				t.Fatalf("public config=%s error=%v", public, err)
			}
		})
	}
}
