package identityhttp

import (
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func TestPersonalInstructionsHTTPContract(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	user := iam.User{ID: "00000000-0000-4000-8000-000000000035", Email: "owner@example.com", Status: iam.UserActive}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{PersonalInstructions: iam.NewService(repository)})
	principal := iam.Principal{SubjectID: user.ID}
	get := "/api/v1/account/ai-instructions-get"
	save := "/api/v1/account/ai-instructions-save"
	history := "/api/v1/account/ai-instructions-history"
	if data := assertEnvelope(t, serve(handler, http.MethodGet, get, "", principal), http.StatusOK, "ok").Data.(map[string]any); data["revision"] != float64(0) {
		t.Fatalf("initial=%#v", data)
	}
	assertEnvelope(t, serve(handler, http.MethodGet, get+"?userId=someone-else", "", principal), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodGet, get, "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodPost, save, `{"text":"x","enabled":true}`, principal), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, save, `{"text":"x","enabled":true,"expectedRevision":0,"userId":"someone-else"}`, principal), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, save, `{"text":"x","enabled":true,"expectedRevision":0}`, principal), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, save, `{"text":"stale","enabled":false,"expectedRevision":0}`, principal), http.StatusConflict, "identity.conflict")
	response := serve(handler, http.MethodGet, history, "", principal)
	data := assertEnvelope(t, response, http.StatusOK, "ok").Data.(map[string]any)
	items := data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["text"] != "x" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("history=%#v cache=%q", data, response.Header().Get("Cache-Control"))
	}
	assertEnvelope(t, serve(handler, http.MethodPost, history, `{}`, principal), http.StatusMethodNotAllowed, "http.method_not_allowed")
	assertEnvelope(t, serve(handler, http.MethodGet, history+"?userId=someone-else", "", principal), http.StatusBadRequest, "http.invalid_request")
}
