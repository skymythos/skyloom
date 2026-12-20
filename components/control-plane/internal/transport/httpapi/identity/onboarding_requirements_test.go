package identityhttp

import (
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestOnboardingRequirementsHTTP(t *testing.T) {
	const path = "/api/v1/account/onboarding-requirements"
	principal := iam.Principal{SubjectID: "user"}
	for _, required := range []bool{false, true} {
		handler := New(Config{EmbeddingRequired: required})
		reply := serve(handler, http.MethodGet, path, "", principal)
		data := assertEnvelope(t, reply, http.StatusOK, "ok").Data.(map[string]any)
		if len(data) != 1 || data["embeddingRequired"] != required {
			t.Fatalf("data = %#v", data)
		}
		if reply.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		assertEnvelope(t, serve(handler, http.MethodGet, path, "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
		assertEnvelope(t, serve(handler, http.MethodGet, path+"?x=1", "", principal), http.StatusBadRequest, "http.invalid_request")
		assertEnvelope(t, serve(handler, http.MethodPost, path, "", principal), http.StatusMethodNotAllowed, "http.method_not_allowed")
	}
}
