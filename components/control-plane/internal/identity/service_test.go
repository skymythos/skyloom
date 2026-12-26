package identity_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/google/uuid"
)

func TestLocalBootstrapLoginAndOpaqueSession(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "Admin@Example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme Engineering", OrganizationSlug: "apigo.ai"})
	if err != nil {
		t.Fatal(err)
	}
	if user.Email != "admin@example.com" {
		t.Fatalf("email = %q", user.Email)
	}
	organization, err := repository.FindOrganization(t.Context(), identity.DefaultOrganizationID)
	if err != nil || organization.Name != "Acme Engineering" || organization.Slug != "apigo.ai" {
		t.Fatalf("organization = %#v, %v", organization, err)
	}
	admin, _ := repository.IsSystemAdmin(t.Context(), user.ID)
	memberships, _ := repository.ListMemberships(t.Context(), user.ID)
	if !admin || len(memberships) != 1 || memberships[0].Role != identity.WorkspaceAdmin {
		t.Fatalf("admin=%t memberships=%#v", admin, memberships)
	}
	publicWorkspaceID := memberships[0].WorkspaceID
	if _, parseErr := uuid.Parse(publicWorkspaceID); parseErr != nil || publicWorkspaceID == legacyPublicWorkspaceID {
		t.Fatalf("public workspace id = %q, parse error = %v", publicWorkspaceID, parseErr)
	}
	workspaces, err := repository.ListWorkspaces(t.Context(), identity.DefaultOrganizationID, false)
	if err != nil || len(workspaces) != 1 || workspaces[0].ID != publicWorkspaceID || workspaces[0].Name != identity.DefaultWorkspaceName || !workspaces[0].Public {
		t.Fatalf("workspaces = %#v, %v", workspaces, err)
	}
	secondRepository := identitytest.NewMemoryRepository()
	secondService := identity.NewService(secondRepository)
	secondUser, err := secondService.Bootstrap(t.Context(), identity.BootstrapInput{Email: "other@example.com", DisplayName: "Other Admin", Password: "correct horse battery staple", OrganizationName: "Other", OrganizationSlug: "other"})
	if err != nil {
		t.Fatal(err)
	}
	secondMemberships, _ := secondRepository.ListMemberships(t.Context(), secondUser.ID)
	if len(secondMemberships) != 1 || secondMemberships[0].WorkspaceID == publicWorkspaceID {
		t.Fatalf("workspace ids are not independently random: first=%q second=%#v", publicWorkspaceID, secondMemberships)
	}
	login, err := service.Login(t.Context(), user.Email, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if login.Token == "" {
		t.Fatal("empty opaque token")
	}
	principal, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || principal.SubjectID != user.ID || !principal.HasRole(identity.RoleSystemAdmin) || !principal.CanAccessWorkspace(publicWorkspaceID) || len(principal.Memberships) != 1 || principal.Memberships[0].WorkspaceName != identity.DefaultWorkspaceName || !principal.Memberships[0].WorkspacePublic || principal.CanAccessWorkspace("private") || !principal.IsPlatformAdmin() {
		t.Fatalf("principal = %#v, ok=%t", principal, ok)
	}
	if err = service.Logout(t.Context(), login.Token); err != nil {
		t.Fatal(err)
	}
	if _, ok = service.Authenticate(t.Context(), login.Token); ok {
		t.Fatal("revoked session was accepted")
	}
	if err = service.Logout(t.Context(), login.Token); err != nil {
		t.Fatalf("repeated logout = %v", err)
	}
}

func TestResolveActivePrincipalDoesNotRequireBrowserSession(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "worker@example.com", DisplayName: "Worker", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	publicWorkspaceID := mustPublicWorkspaceID(t, repository)
	principal, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || principal.SubjectID != user.ID || !principal.CanAccessWorkspace(publicWorkspaceID) {
		t.Fatalf("ResolveActivePrincipal() = %#v, %v", principal, err)
	}
	if _, err := service.ResolveActivePrincipal(t.Context(), "missing-user"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("ResolveActivePrincipal(missing) error = %v", err)
	}
}

func TestResolveLinkedPrincipalUsesCompleteTenantScopedIdentityKey(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "worker@example.com", DisplayName: "Worker", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	reference := identity.ExternalIdentityReference{OrganizationID: identity.DefaultOrganizationID, ConnectionID: identity.DefaultOrganizationID + ":feishu", Provider: "feishu", ExternalTenantID: "tenant-a", Issuer: "https://open.feishu.cn", Subject: "ou_same"}
	if err = repository.CreateIdentityLink(t.Context(), identity.IdentityLink{OrganizationID: reference.OrganizationID, ConnectionID: reference.ConnectionID, Provider: reference.Provider, ExternalTenantID: reference.ExternalTenantID, Issuer: reference.Issuer, Subject: reference.Subject, UserID: user.ID, Status: "active", CreatedAt: identity.Now(service).UTC()}); err != nil {
		t.Fatal(err)
	}
	principal, err := service.ResolveLinkedPrincipal(t.Context(), reference)
	if err != nil || principal.SubjectID != user.ID {
		t.Fatalf("ResolveLinkedPrincipal() = %#v, %v", principal, err)
	}
	if count := repository.SessionCount(); count != 0 {
		t.Fatalf("server callback issued %d browser sessions", count)
	}
	wrongTenant := reference
	wrongTenant.ExternalTenantID = "tenant-b"
	if _, err = service.ResolveLinkedPrincipal(t.Context(), wrongTenant); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("cross-tenant lookup error = %v", err)
	}
	bare := reference
	bare.ExternalTenantID = ""
	if _, err = service.ResolveLinkedPrincipal(t.Context(), bare); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("bare subject lookup error = %v", err)
	}
}

func TestSessionLogoutClearsCookieAndRevokesCurrentSession(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	authenticator := identity.NewSessionAuthenticator(service)
	login := httptest.NewRecorder()
	authenticator.LoginHandler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"email":"admin@example.com","password":"correct horse battery staple"}`)))
	cookie := login.Result().Cookies()[0]
	if !cookie.Secure {
		t.Fatalf("login cookie missing Secure flag: %#v", cookie)
	}
	originalRequest := httptest.NewRequest(http.MethodGet, "/__fusion_preview/example/", nil)
	originalRequest.AddCookie(cookie)
	if _, ok := authenticator.AuthenticateRequest(t.Context(), originalRequest); !ok {
		t.Fatal("original preview request was not authenticated")
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutRequest.AddCookie(cookie)
	logout := httptest.NewRecorder()
	authenticator.LogoutHandler().ServeHTTP(logout, logoutRequest)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d body=%s", logout.Code, logout.Body.String())
	}
	cleared := logout.Result().Cookies()[0]
	if cleared.Name != identity.BrowserSessionCookie || cleared.Value != "" || cleared.MaxAge != -1 || !cleared.HttpOnly {
		t.Fatalf("cleared cookie = %#v", cleared)
	}
	if _, ok := service.Authenticate(t.Context(), cookie.Value); ok {
		t.Fatal("logout did not revoke the server session")
	}
	if _, ok := authenticator.AuthenticateRequest(t.Context(), originalRequest); ok {
		t.Fatal("long-lived preview request retained a logged-out session")
	}
	if _, ok := authenticator.AuthenticateRequest(t.Context(), httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Fatal("request without browser cookie was authenticated")
	}

	idempotent := httptest.NewRecorder()
	authenticator.LogoutHandler().ServeHTTP(idempotent, httptest.NewRequest(http.MethodPost, "/auth/logout", nil))
	if idempotent.Code != http.StatusNoContent || len(idempotent.Result().Cookies()) != 1 {
		t.Fatalf("idempotent logout status=%d cookies=%#v", idempotent.Code, idempotent.Result().Cookies())
	}
}

func TestConcurrentBootstrapHasSingleWinner(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	var wait sync.WaitGroup
	wait.Add(2)
	errorsSeen := make(chan error, 2)
	for index := range 2 {
		go func(index int) {
			defer wait.Done()
			_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: fmt.Sprintf("admin-%d@example.com", index), DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
			errorsSeen <- err
		}(index)
	}
	wait.Wait()
	close(errorsSeen)
	success, conflict := 0, 0
	for err := range errorsSeen {
		if err == nil {
			success++
		} else if errors.Is(err, identity.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
}

func TestBootstrapReusesPreprovisionedPublicWorkspace(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	if err := repository.CreateWorkspace(t.Context(), identity.Workspace{ID: legacyPublicWorkspaceID, Name: "Public", Public: true}); err != nil {
		t.Fatal(err)
	}
	user, err := identity.NewService(repository).Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	memberships, err := repository.ListMemberships(t.Context(), user.ID)
	if err != nil || len(memberships) != 1 || memberships[0].Role != identity.WorkspaceAdmin {
		t.Fatalf("memberships = %#v, %v", memberships, err)
	}
}

func TestSetupEndpointClosesAfterFirstUser(t *testing.T) {
	service := identity.NewService(identitytest.NewMemoryRepository())
	auth := identity.NewSessionAuthenticator(service)
	payload := `{"token":"setup-secret","email":"admin@example.com","displayName":"Admin","password":"correct horse battery staple","organizationName":"Acme Engineering","organizationSlug":"acme-engineering"}`
	first := httptest.NewRecorder()
	auth.SetupHandler("setup-secret").ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/auth/setup", bytes.NewBufferString(payload)))
	if first.Code != http.StatusOK {
		t.Fatalf("first setup status=%d body=%s", first.Code, first.Body.String())
	}
	second := httptest.NewRecorder()
	auth.SetupHandler("setup-secret").ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/auth/setup", bytes.NewBufferString(payload)))
	if second.Code != http.StatusConflict {
		t.Fatalf("second setup status=%d", second.Code)
	}
}

func TestSetupEndpointRequiresOrganizationInformation(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	handler := identity.NewSessionAuthenticator(identity.NewService(repository)).SetupHandler("setup-secret")
	missingOrganization := `{"token":"setup-secret","email":"admin@example.com","displayName":"Admin","password":"correct horse battery staple"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/auth/setup", bytes.NewBufferString(missingOrganization)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("missing organization status=%d body=%s", response.Code, response.Body.String())
	}
	if count, err := repository.CountUsers(t.Context()); err != nil || count != 0 {
		t.Fatalf("user count=%d error=%v", count, err)
	}
}

func TestBootstrapRejectsInvalidOrganizationInformationAtomically(t *testing.T) {
	for name, input := range map[string]identity.BootstrapInput{
		"missing name":       {Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationSlug: "acme"},
		"invalid whitespace": {Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "Acme Engineering!"},
		"invalid underscore": {Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "apigo_ai"},
		"invalid slash":      {Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "apigo/ai"},
	} {
		t.Run(name, func(t *testing.T) {
			repository := identitytest.NewMemoryRepository()
			if _, err := identity.NewService(repository).Bootstrap(t.Context(), input); !errors.Is(err, identity.ErrAuthenticationFailed) {
				t.Fatalf("Bootstrap() error=%v, want ErrAuthenticationFailed", err)
			}
			if count, err := repository.CountUsers(t.Context()); err != nil || count != 0 {
				t.Fatalf("user count=%d error=%v", count, err)
			}
			if _, err := repository.FindOrganization(t.Context(), identity.DefaultOrganizationID); !errors.Is(err, identity.ErrNotFound) {
				t.Fatalf("FindOrganization() error=%v, want ErrNotFound", err)
			}
		})
	}
}

func TestSetupEndpointReportsAvailability(t *testing.T) {
	service := identity.NewService(identitytest.NewMemoryRepository())
	handler := identity.NewSessionAuthenticator(service).SetupHandler("setup-secret")

	before := httptest.NewRecorder()
	handler.ServeHTTP(before, httptest.NewRequest(http.MethodGet, "/auth/setup", nil))
	if before.Code != http.StatusOK || before.Header().Get("Cache-Control") != "no-store" || !strings.Contains(before.Body.String(), `"available":true`) {
		t.Fatalf("before setup status=%d cache=%q body=%s", before.Code, before.Header().Get("Cache-Control"), before.Body.String())
	}

	payload := `{"token":"setup-secret","email":"admin@example.com","displayName":"Admin","password":"correct horse battery staple","organizationName":"Acme Engineering","organizationSlug":"acme-engineering"}`
	created := httptest.NewRecorder()
	handler.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/auth/setup", bytes.NewBufferString(payload)))
	if created.Code != http.StatusOK {
		t.Fatalf("setup status=%d body=%s", created.Code, created.Body.String())
	}

	after := httptest.NewRecorder()
	handler.ServeHTTP(after, httptest.NewRequest(http.MethodGet, "/auth/setup", nil))
	if after.Code != http.StatusOK || !strings.Contains(after.Body.String(), `"available":false`) {
		t.Fatalf("after setup status=%d body=%s", after.Code, after.Body.String())
	}

	disabled := httptest.NewRecorder()
	identity.NewSessionAuthenticator(identity.NewService(identitytest.NewMemoryRepository())).SetupHandler("").ServeHTTP(disabled, httptest.NewRequest(http.MethodGet, "/auth/setup", nil))
	if disabled.Code != http.StatusOK || !strings.Contains(disabled.Body.String(), `"available":false`) {
		t.Fatalf("disabled setup status=%d body=%s", disabled.Code, disabled.Body.String())
	}
}

func TestSystemAdminDoesNotBypassWorkspaceMembership(t *testing.T) {
	principal := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{legacyPublicWorkspaceID}}
	if !principal.CanAccessWorkspace(legacyPublicWorkspaceID) || principal.CanAccessWorkspace("private") {
		t.Fatalf("workspace access = %#v", principal)
	}
}

func TestExternalLoginUsesExplicitIdentityLinkAndExistingSessionModel(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	now := identity.Now(service).UTC()
	link := identity.IdentityLink{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "user-open-id", UserID: user.ID, CreatedAt: now}
	if err = repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}

	login, err := service.ExternalLogin(t.Context(), identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: " LARK ", Issuer: "tenant-a", Subject: "user-open-id", Email: "different@example.com"}, identity.ExternalLoginConfig{})
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || principal.SubjectID != user.ID || principal.Email != user.Email {
		t.Fatalf("principal=%#v ok=%t", principal, ok)
	}

	withoutProfile, err := service.ExternalLogin(t.Context(), identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "user-open-id"}, identity.ExternalLoginConfig{})
	if err != nil || withoutProfile.Token == "" {
		t.Fatalf("linked login without profile=%#v err=%v", withoutProfile, err)
	}
}

func TestExternalLoginAutoProvisionCreatesNewLinkedUser(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	publicWorkspaceID := mustPublicWorkspaceID(t, repository)
	external := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "new-open-id", Email: " New.Member@Example.com ", DisplayName: " New Member "}
	login, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || principal.Email != "new.member@example.com" || principal.DisplayName != "New Member" || !principal.CanAccessWorkspace(publicWorkspaceID) || principal.HasRole(identity.RoleSystemAdmin) {
		t.Fatalf("principal=%#v ok=%t", principal, ok)
	}
	link, err := repository.FindIdentityLink(t.Context(), identity.DefaultOrganizationID, "lark-primary", "lark", "tenant-a", "tenant-a", "new-open-id")
	if err != nil || link.UserID != principal.SubjectID {
		t.Fatalf("link=%#v err=%v", link, err)
	}
	if _, err = service.Login(t.Context(), principal.Email, "any local password"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("external-only local login error=%v", err)
	}

	second, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{})
	if err != nil || second.Token == "" {
		t.Fatalf("linked second login=%#v err=%v", second, err)
	}
	if count, countErr := repository.CountUsers(t.Context()); countErr != nil || count != 2 {
		t.Fatalf("user count=%d err=%v", count, countErr)
	}
}

func TestExternalLoginRejectsIncompleteProfileWithoutSideEffects(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	external := identity.ExternalIdentity{ConnectionID: "feishu-primary", Provider: "feishu", Issuer: "https://open.feishu.cn", Subject: "ou_missing_email", DisplayName: "Remote Member"}
	login, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
	if !errors.Is(err, identity.ErrExternalProfileIncomplete) || !errors.Is(err, identity.ErrAuthenticationFailed) || login.Token != "" {
		t.Fatalf("login=%#v err=%v", login, err)
	}
	if _, err = repository.FindIdentityLink(t.Context(), identity.DefaultOrganizationID, external.ConnectionID, external.Provider, external.Issuer, external.Issuer, external.Subject); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("unexpected identity link error=%v", err)
	}
	if count, countErr := repository.CountUsers(t.Context()); countErr != nil || count != 1 {
		t.Fatalf("user count=%d err=%v", count, countErr)
	}
}

func TestExternalLoginRejectsUnknownIdentityAndEmailAutoBinding(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "member@example.com", DisplayName: "Member", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	external := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "unbound-open-id", Email: user.Email, DisplayName: "Remote Member"}
	if _, err = service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{}); !errors.Is(err, identity.ErrExternalIdentityNotBound) || !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("unknown identity (existing email, bound-only) error=%v", err)
	}
	newExternal := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", Issuer: "tenant-a", Subject: "unbound-new-open-id", Email: "newcomer@example.com", DisplayName: "Newcomer"}
	if _, err = service.ExternalLogin(t.Context(), newExternal, identity.ExternalLoginConfig{}); !errors.Is(err, identity.ErrExternalIdentityNotBound) || !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("unknown identity (unregistered email, bound-only) error=%v", err)
	}
	if _, err = service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true}); !errors.Is(err, identity.ErrExternalIdentityLinkRequired) || !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("email auto-bind error=%v", err)
	}
	if _, err = repository.FindIdentityLink(t.Context(), identity.DefaultOrganizationID, external.ConnectionID, external.Provider, external.Issuer, external.Issuer, external.Subject); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("unexpected identity link error=%v", err)
	}
	if count, countErr := repository.CountUsers(t.Context()); countErr != nil || count != 1 {
		t.Fatalf("user count=%d err=%v", count, countErr)
	}
}

func TestIdentityLinkEnforcesOneActiveIdentityPerOrganizationUser(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	base := identity.IdentityLink{ConnectionID: "connection-a", Provider: "lark", Issuer: "tenant-a", Subject: "subject-a", UserID: user.ID, CreatedAt: identity.Now(service).UTC()}
	if err = repository.CreateIdentityLink(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if err = repository.CreateIdentityLink(t.Context(), base); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("duplicate link error=%v", err)
	}
	for _, link := range []identity.IdentityLink{
		{ConnectionID: "connection-b", Provider: base.Provider, Issuer: base.Issuer, Subject: base.Subject, UserID: user.ID, CreatedAt: base.CreatedAt},
		{ConnectionID: base.ConnectionID, Provider: "slack", Issuer: base.Issuer, Subject: base.Subject, UserID: user.ID, CreatedAt: base.CreatedAt},
		{ConnectionID: base.ConnectionID, Provider: base.Provider, Issuer: "tenant-b", Subject: base.Subject, UserID: user.ID, CreatedAt: base.CreatedAt},
		{ConnectionID: base.ConnectionID, Provider: base.Provider, Issuer: base.Issuer, Subject: "subject-b", UserID: user.ID, CreatedAt: base.CreatedAt},
	} {
		if err = repository.CreateIdentityLink(t.Context(), link); !errors.Is(err, identity.ErrConflict) {
			t.Fatalf("second active link=%#v error=%v", link, err)
		}
	}
}

func TestExternalIdentityUnionIDResolutionAndBackfill(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	// Legacy login without union_id, then backfill on next login.
	legacy := identity.ExternalIdentity{ConnectionID: "lark-primary", Provider: "lark", ExternalTenantID: "tenant-1", Issuer: "https://open.feishu.cn", Subject: "ou_legacy", Email: "legacy@example.com", DisplayName: "Legacy"}
	if _, err := service.ExternalLogin(t.Context(), legacy, identity.ExternalLoginConfig{AutoProvision: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ResolveLinkedPrincipalByUnionID(t.Context(), identity.DefaultOrganizationID, "feishu", "tenant-1", "on_legacy"); !errors.Is(err, identity.ErrExternalIdentityNotBound) {
		t.Fatalf("before backfill err = %v, want ErrExternalIdentityNotBound", err)
	}
	withUnion := legacy
	withUnion.ExternalUnionID = "on_legacy"
	if _, err := service.ExternalLogin(t.Context(), withUnion, identity.ExternalLoginConfig{}); err != nil {
		t.Fatal(err)
	}
	principal, err := service.ResolveLinkedPrincipalByUnionID(t.Context(), identity.DefaultOrganizationID, "feishu", "tenant-1", "on_legacy")
	if err != nil || principal.Email != "legacy@example.com" {
		t.Fatalf("ResolveLinkedPrincipalByUnionID after backfill = (%+v, %v)", principal, err)
	}
	// Cross-tenant isolation: wrong tenant must fail.
	if _, err := service.ResolveLinkedPrincipalByUnionID(t.Context(), identity.DefaultOrganizationID, "feishu", "tenant-other", "on_legacy"); !errors.Is(err, identity.ErrExternalIdentityNotBound) {
		t.Fatalf("cross-tenant lookup = %v, want ErrExternalIdentityNotBound", err)
	}
	// Another user cannot bind the same union_id in the same tenant.
	otherLogin, err := service.ExternalLogin(t.Context(), identity.ExternalIdentity{
		ConnectionID: "lark-primary", Provider: "lark", ExternalTenantID: "tenant-1", Issuer: "https://open.feishu.cn", Subject: "ou_other_init", ExternalUnionID: "on_other_init", Email: "other@example.com", DisplayName: "Other",
	}, identity.ExternalLoginConfig{AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	otherPrincipal, ok := service.Authenticate(t.Context(), otherLogin.Token)
	if !ok {
		t.Fatal("authenticate other failed")
	}
	if _, err := service.BindExternalIdentity(t.Context(), otherPrincipal.SubjectID, identity.ExternalIdentity{
		OrganizationID: identity.DefaultOrganizationID, ConnectionID: "feishu-2", Provider: "feishu", ExternalTenantID: "tenant-1", Issuer: "https://open.feishu.cn", Subject: "ou_other", ExternalUnionID: "on_legacy",
	}); !errors.Is(err, identity.ErrExternalIdentityAlreadyLinked) {
		t.Fatalf("duplicate union_id bind = %v, want ErrExternalIdentityAlreadyLinked", err)
	}
}
