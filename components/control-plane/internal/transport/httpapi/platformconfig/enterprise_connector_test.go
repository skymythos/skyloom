package platformconfighttp

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type fakeEnterpriseConnector struct {
	EnterpriseConnector
	configs     []enterpriseconnector.ProviderConfig
	verified    enterpriseconnector.VerifiedTenant
	verifyErr   error
	activateErr error
	lastSave    enterpriseconnector.SaveProviderConfigRequest
	lastCheck   enterpriseconnector.VerifyProviderCredentialsRequest
}

func (f *fakeEnterpriseConnector) ListProviderConfigs(_ context.Context, principal enterpriseconnector.Principal, organizationID string) ([]enterpriseconnector.ProviderConfig, error) {
	if !principal.CanAdminOrganization(organizationID) {
		return nil, enterpriseconnector.ErrForbidden
	}
	return f.configs, nil
}

func (f *fakeEnterpriseConnector) SaveProviderConfig(_ context.Context, _ enterpriseconnector.Principal, request enterpriseconnector.SaveProviderConfigRequest) (enterpriseconnector.ProviderConfig, error) {
	f.lastSave = request
	saved := request.Config
	saved.ExternalTenantID, saved.Revision = "tk_server", request.ExpectedRevision+1
	return saved, nil
}

func (f *fakeEnterpriseConnector) VerifyProviderCredentials(_ context.Context, _ enterpriseconnector.Principal, request enterpriseconnector.VerifyProviderCredentialsRequest) (enterpriseconnector.VerifiedTenant, error) {
	f.lastCheck = request
	return f.verified, f.verifyErr
}

func (f *fakeEnterpriseConnector) ActivateProvider(_ context.Context, _ enterpriseconnector.Principal, request enterpriseconnector.ActivateProviderRequest) (enterpriseconnector.OrganizationIMPolicy, error) {
	return enterpriseconnector.OrganizationIMPolicy{OrganizationID: request.OrganizationID, ActiveProvider: request.Provider, Revision: request.ExpectedRevision + 1}, f.activateErr
}

type projectingEnterpriseConnector struct{ *fakeEnterpriseConnector }

func (f *projectingEnterpriseConnector) ProjectConsoleAddress(_ context.Context, config enterpriseconnector.ProviderConfig) (enterpriseconnector.ProviderConfig, error) {
	config.PublicBaseURL = "https://console.example"
	config.LoginCallbackURL = config.PublicBaseURL + "/auth/enterprise/" + config.ID + "/callback"
	return config, nil
}

func TestUnconfiguredEnterpriseProviderProjectsConsoleAddress(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	handler := New(Config{Enterprise: &projectingEnterpriseConnector{&fakeEnterpriseConnector{}}})
	response := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/enterprise-connector/get?organizationId=org-1&provider=lark", "", admin, ""), http.StatusOK, "ok")
	data := response.Data.(map[string]any)
	if data["publicBaseUrl"] != "https://console.example" || data["loginCallbackUrl"] != "https://console.example/auth/enterprise/lark/callback" {
		t.Fatalf("unconfigured provider = %#v", data)
	}
}

type fakeMessageChannels struct{ status imgateway.ChannelStatus }

func (f fakeMessageChannels) MessageChannelStatus(context.Context, string) imgateway.ChannelStatus {
	return f.status
}

func TestUnconfiguredEnterpriseProviderRetainsOrganizationPolicyRevision(t *testing.T) {
	t.Parallel()
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	for _, provider := range []string{"wecom", "dingtalk", "slack"} {
		t.Run(provider, func(t *testing.T) {
			service := &fakeEnterpriseConnector{configs: []enterpriseconnector.ProviderConfig{{ID: "lark", Revision: 3, Active: true, PolicyRevision: 5}}}
			handler := New(Config{Enterprise: service})
			path := "/api/v1/enterprise-connector/get?organizationId=org-1&provider=" + provider
			envelope := assertEnvelope(t, serve(handler, http.MethodGet, path, "", admin, ""), http.StatusOK, "ok")
			data := envelope.Data.(map[string]any)
			if data["id"] != provider || data["revision"] != float64(0) || data["policyRevision"] != float64(5) || data["active"] == true {
				t.Fatalf("unconfigured provider lost policy snapshot: %#v", data)
			}
		})
	}
}

func TestEnterpriseConnectorVerifyCredentialsHTTPContract(t *testing.T) {
	t.Parallel()
	service := &fakeEnterpriseConnector{verified: enterpriseconnector.VerifiedTenant{TenantKey: "2ed263bf32cf1651", TenantName: "Acme"}}
	handler := New(Config{Enterprise: service})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	body := `{"organizationId":"org-1","provider":"feishu","region":"feishu","appId":"cli_a","appSecret":"secret-a","expectedRevision":0}`
	// Verification is a read-only POST: no Idempotency-Key is required.
	recorder := serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, admin, "")
	envelope := assertEnvelope(t, recorder, http.StatusOK, "ok")
	data := envelope.Data.(map[string]any)
	if data["tenantKey"] != "2ed263bf32cf1651" || data["tenantName"] != "Acme" || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("data=%#v headers=%v", data, recorder.Header())
	}
	if service.lastCheck.AppSecret == nil || *service.lastCheck.AppSecret != "secret-a" || service.lastCheck.Provider != "feishu" {
		t.Fatalf("request=%#v", service.lastCheck)
	}
	member := iam.Principal{SubjectID: "member"}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, member, ""), http.StatusForbidden, "auth.forbidden")
	service.verifyErr = enterpriseconnector.ErrCredentialsRejected
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, admin, ""), http.StatusUnprocessableEntity, "enterprise_connector.credentials_rejected")
	service.verifyErr = enterpriseconnector.ErrScopeMissing
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, admin, ""), http.StatusUnprocessableEntity, "enterprise_connector.scope_missing")
	service.verifyErr = enterpriseconnector.ErrApplicationScopeMissing
	envelope = assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, admin, ""), http.StatusUnprocessableEntity, "enterprise_connector.application_scope_missing")
	data = envelope.Data.(map[string]any)
	scopes, ok := data["requiredScopes"].([]any)
	if envelope.Info != "The application lacks permission to read its configured user scopes." || !ok || len(scopes) != 1 || scopes[0] != "application:application:self_manage" {
		t.Fatalf("application scope error = %#v", envelope)
	}
	service.verifyErr = enterpriseconnector.ErrProviderUnavailable
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", body, admin, ""), http.StatusBadGateway, "enterprise_connector.provider_unavailable")
	service.verifyErr = enterpriseconnector.ErrSecretUnavailable
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/verify-credentials", strings.Replace(body, `"appSecret":"secret-a",`, "", 1), admin, ""), http.StatusUnprocessableEntity, "enterprise_connector.secret_unavailable")
	if service.lastCheck.AppSecret != nil {
		t.Fatalf("omitted secret decoded as %q", *service.lastCheck.AppSecret)
	}
	// Save forwards messageEnabled and the server response carries the
	// discovered tenant, not the client value.
	saveBody := `{"organizationId":"org-1","provider":"feishu","region":"feishu","appId":"cli_a","externalTenantId":"client","publicBaseUrl":"https://fusion.example","loginEnabled":true,"contentEnabled":false,"messageEnabled":true,"autoProvision":false,"expectedRevision":0}`
	envelope = assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/save", saveBody, admin, "key-1"), http.StatusCreated, "ok")
	saved := envelope.Data.(map[string]any)
	if saved["externalTenantId"] != "tk_server" || saved["messageEnabled"] != true || !service.lastSave.Config.MessageEnabled {
		t.Fatalf("saved=%#v request=%#v", saved, service.lastSave)
	}
}

func TestEnterpriseConnectorMessageStatusHTTPContract(t *testing.T) {
	t.Parallel()
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	service := &fakeEnterpriseConnector{configs: []enterpriseconnector.ProviderConfig{{ID: "feishu", Revision: 4, MessageEnabled: true}, {ID: "lark", Revision: 2}}}
	observed := imgateway.ChannelStatus{Provider: "feishu", Revision: 4, State: imgateway.StateConnected, UpdatedAt: time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC)}
	handler := New(Config{Enterprise: service, MessageChannels: fakeMessageChannels{status: observed}})
	envelope := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=feishu", "", admin, ""), http.StatusOK, "ok")
	data := envelope.Data.(map[string]any)
	if data["state"] != "connected" || data["revision"] != float64(4) || data["provider"] != "feishu" || data["updatedAt"] != "2026-09-12T08:00:00Z" {
		t.Fatalf("connected data=%#v", data)
	}
	// A provider without the flag is disabled regardless of the controller.
	envelope = assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=lark", "", admin, ""), http.StatusOK, "ok")
	if data = envelope.Data.(map[string]any); data["state"] != "disabled" || data["revision"] != float64(2) {
		t.Fatalf("disabled data=%#v", data)
	}
	// A controller that still holds the previous revision reports connecting
	// for the saved revision.
	stale := New(Config{Enterprise: service, MessageChannels: fakeMessageChannels{status: imgateway.ChannelStatus{Provider: "feishu", Revision: 3, State: imgateway.StateConnected}}})
	envelope = assertEnvelope(t, serve(stale, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=feishu", "", admin, ""), http.StatusOK, "ok")
	if data = envelope.Data.(map[string]any); data["state"] != "connecting" || data["revision"] != float64(4) {
		t.Fatalf("stale data=%#v", data)
	}
	// Without a controller the flag cannot be honored.
	none := New(Config{Enterprise: service})
	envelope = assertEnvelope(t, serve(none, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=feishu", "", admin, ""), http.StatusOK, "ok")
	if data = envelope.Data.(map[string]any); data["state"] != "configuration_unavailable" {
		t.Fatalf("no controller data=%#v", data)
	}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=teams", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=feishu", "", iam.Principal{SubjectID: "member"}, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/message-status", "{}", admin, "k"), http.StatusMethodNotAllowed, "request.method_not_allowed")
}

func TestEnterpriseConnectorActivateReportsIdentityRebindConflict(t *testing.T) {
	t.Parallel()
	service := &fakeEnterpriseConnector{activateErr: enterpriseconnector.ErrIdentityRebindRequired}
	handler := New(Config{Enterprise: service})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	body := `{"organizationId":"org-1","provider":"feishu","expectedRevision":4}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/activate", body, admin, "activate-1"), http.StatusConflict, "enterprise_connector.identity_rebind_required")
}

func TestEnterpriseCLIConfigurationHTTPPreservesOmittedSwitch(t *testing.T) {
	service := &fakeEnterpriseConnector{}
	handler := New(Config{Enterprise: service})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	base := `{"organizationId":"org-1","provider":"lark","region":"lark","appId":"app","externalTenantId":"tenant","publicBaseUrl":"https://fusion.example","loginEnabled":false,"contentEnabled":true,"autoProvision":false,"expectedRevision":2`
	body := base + `,"larkCLIEnabled":true}`
	envelope := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/save", body, admin, "cli-save"), http.StatusOK, "ok")
	data := envelope.Data.(map[string]any)
	if data["larkCLIEnabled"] != true || !service.lastSave.Config.LarkCLIEnabled || service.lastSave.LarkCLIUnchanged {
		t.Fatalf("CLI configuration was not saved: %#v", service.lastSave.Config)
	}
	if _, exists := data["larkCLIScopes"]; exists {
		t.Fatalf("response exposes removed scope configuration: %#v", data)
	}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/save", base+`}`, admin, "cli-omit"), http.StatusOK, "ok")
	if !service.lastSave.LarkCLIUnchanged {
		t.Fatal("older client erased CLI fields")
	}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/enterprise-connector/save", base+`,"larkCLIEnabled":false}`, admin, "cli-disable"), http.StatusOK, "ok")
	if service.lastSave.LarkCLIUnchanged || service.lastSave.Config.LarkCLIEnabled {
		t.Fatal("explicit disable preserved enabled state")
	}
}
