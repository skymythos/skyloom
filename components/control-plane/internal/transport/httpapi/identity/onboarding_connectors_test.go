package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type onboardingConnectorRepository struct {
	connectordefinition.Repository
	definitions []connectordefinition.ConnectorDefinition
	err         error
}

func (r *onboardingConnectorRepository) ListConnectorDefinitions(_ context.Context, workspace string, includeHidden bool) ([]connectordefinition.ConnectorDefinition, error) {
	if r.err != nil {
		return nil, r.err
	}
	values := []connectordefinition.ConnectorDefinition{}
	for _, value := range r.definitions {
		if value.WorkspaceID == workspace && (includeHidden || value.Exposed) {
			values = append(values, value)
		}
	}
	return values, nil
}

func onboardingConnectorHTTPFixture(t *testing.T) (*Handler, *onboardingConnectorRepository, iam.Principal) {
	t.Helper()
	repository := &onboardingConnectorRepository{definitions: []connectordefinition.ConnectorDefinition{
		{ID: "git-hidden", WorkspaceID: "a", Name: "hidden secret name", Description: "hidden secret description", AuthorizationURL: "https://private-secret.example"},
		{ID: "git-visible", WorkspaceID: "a", Exposed: true},
		{ID: "git-custom", WorkspaceID: "a", Custom: true},
		{ID: "git-other", WorkspaceID: "b"},
	}}
	service, err := connectordefinition.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "member", Status: iam.UserActive, Roles: []iam.Role{iam.RoleWorkspaceMember}, WorkspaceIDs: []string{"a"}}
	return New(Config{OnboardingConnectors: service}), repository, principal
}

func TestOnboardingHiddenConnectorsHTTPProjectionAndEmptyDefault(t *testing.T) {
	handler, repository, principal := onboardingConnectorHTTPFixture(t)
	path := "/api/v1/account/onboarding-hidden-connectors?workspaceId=a"
	reply := serve(handler, http.MethodGet, path, "", principal)
	data := assertEnvelope(t, reply, http.StatusOK, "ok").Data.(map[string]any)
	ids := data["ids"].([]any)
	if len(data) != 1 || len(ids) != 1 || ids[0] != "git-hidden" || reply.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("projection=%#v cache=%q", data, reply.Header().Get("Cache-Control"))
	}
	if strings.Contains(reply.Body.String(), "secret") || strings.Contains(reply.Body.String(), "git-custom") || strings.Contains(reply.Body.String(), "git-other") {
		t.Fatalf("response disclosed hidden definition metadata: %s", reply.Body.String())
	}
	repository.definitions = nil
	data = assertEnvelope(t, serve(handler, http.MethodGet, path, "", principal), http.StatusOK, "ok").Data.(map[string]any)
	if ids, ok := data["ids"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("default=%#v", data)
	}
}

func TestOnboardingHiddenConnectorsHTTPAuthenticationAndQuery(t *testing.T) {
	handler, _, principal := onboardingConnectorHTTPFixture(t)
	path := "/api/v1/account/onboarding-hidden-connectors"
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=a", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=b", "", principal), http.StatusForbidden, "auth.forbidden")
	for _, query := range []string{"", "?workspaceId=", "?workspaceId=a&userId=admin", "?workspaceId=a&includeHidden=true", "?workspaceId=a&workspaceId=b", "?workspaceId=a&version=1"} {
		assertEnvelope(t, serve(handler, http.MethodGet, path+query, "", principal), http.StatusBadRequest, "http.invalid_request")
	}
	assertEnvelope(t, serve(handler, http.MethodPost, path+"?workspaceId=a", "{}", principal), http.StatusMethodNotAllowed, "http.method_not_allowed")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=a", "", iam.Principal{SubjectID: "admin", Status: iam.UserActive, Roles: []iam.Role{iam.RoleSystemAdmin}}), http.StatusForbidden, "auth.forbidden")
	for _, principal := range []iam.Principal{
		{SubjectID: "inactive", Status: iam.UserSuspended, WorkspaceIDs: []string{"a"}},
		{SubjectID: "service", Status: iam.UserActive, Kind: iam.UserKindService, WorkspaceIDs: []string{"a"}},
	} {
		assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=a", "", principal), http.StatusForbidden, "auth.forbidden")
	}
}

func TestOnboardingHiddenConnectorsHTTPFailureIsClosed(t *testing.T) {
	handler, repository, principal := onboardingConnectorHTTPFixture(t)
	path := "/api/v1/account/onboarding-hidden-connectors?workspaceId=a"
	repository.err = errors.New("secret database connection failed")
	reply := serve(handler, http.MethodGet, path, "", principal)
	assertEnvelope(t, reply, http.StatusInternalServerError, "identity.operation_failed")
	if strings.Contains(reply.Body.String(), "secret") {
		t.Fatalf("backend error was disclosed: %s", reply.Body.String())
	}
	repository.err = connectordefinition.ErrInvalid
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", principal), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(New(Config{}), http.MethodGet, path, "", principal), http.StatusServiceUnavailable, "identity.unavailable")
}
