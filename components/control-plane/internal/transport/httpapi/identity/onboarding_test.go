package identityhttp

import (
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func onboardingHTTPFixture(t *testing.T) (*Handler, iam.Principal) {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	user := iam.User{ID: "00000000-0000-4000-8000-000000000073", Email: "onboarding@example.com", Status: iam.UserActive}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	return New(Config{Onboarding: iam.NewService(repository)}), iam.Principal{SubjectID: user.ID}
}

func TestAccountOnboardingHTTPDefaultAndAuthentication(t *testing.T) {
	handler, principal := onboardingHTTPFixture(t)
	path := "/api/v1/account/onboarding-get"
	reply := serve(handler, http.MethodGet, path, "", principal)
	data := assertEnvelope(t, reply, http.StatusOK, "ok").Data.(map[string]any)
	if len(data) != 5 || data["version"] != float64(1) || data["revision"] != float64(0) || data["setupCompleted"] != false || data["tourCompleted"] != false || data["tourDismissed"] != false {
		t.Fatalf("default=%#v", data)
	}
	if reply.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache=%q", reply.Header().Get("Cache-Control"))
	}
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", iam.Principal{SubjectID: "missing"}), http.StatusNotFound, "identity.not_found")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/account/onboarding-save", `{"action":"complete-setup","expectedRevision":0}`, iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?userId=other", "", principal), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, path, "{}", principal), http.StatusMethodNotAllowed, "http.method_not_allowed")
	assertEnvelope(t, serve(New(Config{}), http.MethodGet, path, "", principal), http.StatusServiceUnavailable, "identity.unavailable")
}

func TestAccountOnboardingHTTPInvalidInputsAndOrdering(t *testing.T) {
	handler, principal := onboardingHTTPFixture(t)
	path := "/api/v1/account/onboarding-save"
	for _, body := range []string{
		`{}`, `{"action":"complete-setup"}`,
		`{"action":"complete-setup","expectedRevision":null}`,
		`{"action":"complete-setup","expectedRevision":-1}`,
		`{"action":"complete-setup","expectedRevision":0.5}`,
		`{"action":"complete-setup","expectedRevision":0,"version":2}`,
		`{"action":"complete-setup","expectedRevision":0,"userId":"other"}`,
		`{"action":"unknown","expectedRevision":0}`,
		`{"action":"complete-tour","expectedRevision":0}`,
		`{"action":"dismiss-tour","expectedRevision":0}`,
	} {
		assertEnvelope(t, serve(handler, http.MethodPost, path, body, principal), http.StatusBadRequest, "http.invalid_request")
	}
	assertEnvelope(t, serve(handler, http.MethodPost, path+"?version=2", `{"action":"complete-setup","expectedRevision":0}`, principal), http.StatusBadRequest, "http.invalid_request")
}

func TestAccountOnboardingHTTPSaveCASAndDuplicate(t *testing.T) {
	handler, principal := onboardingHTTPFixture(t)
	path := "/api/v1/account/onboarding-save"
	assertEnvelope(t, serve(handler, http.MethodPost, path, `{"action":"complete-setup","expectedRevision":0}`, principal), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, path, `{"action":"complete-setup","expectedRevision":0}`, principal), http.StatusConflict, "identity.conflict")
	saved := assertEnvelope(t, serve(handler, http.MethodPost, path, `{"action":"complete-tour","expectedRevision":1}`, principal), http.StatusOK, "ok").Data.(map[string]any)
	repeated := assertEnvelope(t, serve(handler, http.MethodPost, path, `{"action":"complete-tour","expectedRevision":2}`, principal), http.StatusOK, "ok").Data.(map[string]any)
	if saved["revision"] != float64(2) || repeated["revision"] != float64(2) || repeated["tourCompleted"] != true {
		t.Fatalf("saved=%#v repeated=%#v", saved, repeated)
	}
}
