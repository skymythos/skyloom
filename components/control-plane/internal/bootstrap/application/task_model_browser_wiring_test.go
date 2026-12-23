package application

import (
	"net/http"
	"net/http/httptest"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func TestOfficialModelBrowserSessionWiringWithoutPersonalRunner(t *testing.T) {
	t.Parallel()
	service := identity.NewService(identitytest.NewMemoryRepository())
	input := identity.BootstrapInput{
		Email: "owner@example.test", DisplayName: "Owner", Password: "test-browser-session-secret",
		OrganizationName: "Workspace Fixture", OrganizationSlug: "workspace-fixture",
	}
	owner, err := service.Bootstrap(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	f := foundation{identity: identityModule{service: service}, stores: &infra{}}
	ports := newTaskServices(f, &execution{}, testCollabLayer())
	if ports.BrowserSession == nil || ports.PersonalRunnerBrowser != nil {
		t.Fatal("official provider browser authentication depends on the Personal Runner feature")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", nil)
	actor := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: owner.ID})
	if _, ok := ports.BrowserSession(actor, req); ok {
		t.Fatal("a restored principal was accepted without a browser session")
	}
	session, err := service.Login(t.Context(), input.Email, input.Password)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	identity.SetBrowserSession(response, req, session)
	for _, cookie := range response.Result().Cookies() {
		req.AddCookie(cookie)
	}
	if principal, ok := ports.BrowserSession(actor, req); !ok || principal.SubjectID != owner.ID {
		t.Fatal("a real browser session was not accepted while Personal Runner was disabled")
	}
	if err := service.Logout(t.Context(), session.Token); err != nil {
		t.Fatal(err)
	}
	if _, ok := ports.BrowserSession(actor, req); ok {
		t.Fatal("revoked browser session was accepted")
	}
}
