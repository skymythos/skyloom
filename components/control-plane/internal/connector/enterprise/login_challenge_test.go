package enterpriseconnector_test

import (
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoginChallengeAuthorizesWithoutLeakingOutcomeAndCompletesOnce(t *testing.T) {
	repository := enterpriseconnectortest.NewMemoryRepository()
	provider := &fakeProvider{id: "lark"}
	oauth, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 4, 9, 0, 0, 0, time.UTC)
	challenge, err := enterpriseconnector.NewLoginChallengeService(enterpriseconnector.LoginChallengeConfig{Repository: repository, OAuth: oauth, Cipher: testCipher{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	created, err := challenge.Create(t.Context(), enterpriseconnector.LoginChallengeCreateRequest{BrowserNonce: "desktop-proof", Provider: "lark", ReturnTo: "/w/platform/tasks"})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.ExpiresAt != now.Add(enterpriseconnector.LoginChallengeTTL) || !strings.Contains(created.AuthorizationURL, "state=") {
		t.Fatalf("created=%#v", created)
	}
	record, err := repository.GetLoginChallenge(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(record.BrowserNonceHash), "desktop-proof") || len(record.OAuthStateHash) == 0 || record.Outcome.Token.Ciphertext != "" {
		t.Fatalf("challenge was not safely stored: %#v", record)
	}
	if _, err = challenge.Status(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: created.ID, BrowserNonce: "wrong"}); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("wrong nonce error=%v", err)
	}
	status, err := challenge.Authorize(t.Context(), enterpriseconnector.LoginChallengeAuthorizeRequest{Callback: enterpriseconnector.OAuthCallback{State: stateFromURL(t, created.AuthorizationURL), Code: "desktop-login"}})
	if err != nil {
		t.Fatal(err)
	}
	if status.State != enterpriseconnector.LoginChallengeAuthorized {
		t.Fatalf("authorize status=%#v", status)
	}
	encoded, err := json.Marshal(status)
	if err != nil || strings.Contains(string(encoded), "session") || strings.Contains(string(encoded), "user-external") {
		t.Fatalf("status leaked outcome: %s, error=%v", encoded, err)
	}
	status, err = challenge.Status(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: created.ID, BrowserNonce: "desktop-proof"})
	if err != nil || status.State != enterpriseconnector.LoginChallengeAuthorized {
		t.Fatalf("status=%#v error=%v", status, err)
	}

	var outcomes [2]enterpriseconnector.LoginOutcome
	var results [2]error
	var wait sync.WaitGroup
	for i := range outcomes {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			outcomes[i], results[i] = challenge.Complete(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: created.ID, BrowserNonce: "desktop-proof"})
		}(i)
	}
	wait.Wait()
	successes := 0
	for i := range outcomes {
		if results[i] == nil {
			successes++
			if outcomes[i].SessionToken != "session" || outcomes[i].UserID != "user-external" || outcomes[i].ReturnTo != "/w/platform/tasks" {
				t.Fatalf("outcome=%#v", outcomes[i])
			}
		} else if !errors.Is(results[i], enterpriseconnector.ErrAuthorization) {
			t.Fatalf("complete error=%v", results[i])
		}
	}
	if successes != 1 {
		t.Fatalf("completion successes=%d errors=%#v", successes, results)
	}
}

func TestLoginChallengeCancelRejectsAuthorizeAndExpiryIsVisibleOnlyToBrowser(t *testing.T) {
	repository := enterpriseconnectortest.NewMemoryRepository()
	provider := &fakeProvider{id: "lark"}
	oauth, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Providers: []enterpriseconnector.Provider{provider}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 4, 9, 0, 0, 0, time.UTC)
	challenge, err := enterpriseconnector.NewLoginChallengeService(enterpriseconnector.LoginChallengeConfig{Repository: repository, OAuth: oauth, Cipher: testCipher{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	canceled, err := challenge.Create(t.Context(), enterpriseconnector.LoginChallengeCreateRequest{BrowserNonce: "browser-a", Provider: "lark"})
	if err != nil {
		t.Fatal(err)
	}
	status, err := challenge.Cancel(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: canceled.ID, BrowserNonce: "browser-a"})
	if err != nil || status.State != enterpriseconnector.LoginChallengeCanceled {
		t.Fatalf("cancel status=%#v error=%v", status, err)
	}
	if _, err = challenge.Authorize(t.Context(), enterpriseconnector.LoginChallengeAuthorizeRequest{ID: canceled.ID, Callback: enterpriseconnector.OAuthCallback{State: stateFromURL(t, canceled.AuthorizationURL), Code: "ignored"}}); !errors.Is(err, enterpriseconnector.ErrAuthorizationExpired) {
		t.Fatalf("canceled authorize must require a new request: %v", err)
	}

	expired, err := challenge.Create(t.Context(), enterpriseconnector.LoginChallengeCreateRequest{BrowserNonce: "browser-b", Provider: "lark"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(enterpriseconnector.LoginChallengeTTL)
	status, err = challenge.Status(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: expired.ID, BrowserNonce: "browser-b"})
	if err != nil || status.State != enterpriseconnector.LoginChallengeExpired {
		t.Fatalf("expired status=%#v error=%v", status, err)
	}
	if _, err = challenge.Complete(t.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: expired.ID, BrowserNonce: "browser-b"}); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("expired complete error=%v", err)
	}
}
