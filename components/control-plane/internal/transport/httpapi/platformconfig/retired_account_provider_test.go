package platformconfighttp

import (
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestRetiredAccountProviderCannotBeConfigured(t *testing.T) {
	handler := New(Config{Enterprise: &fakeEnterpriseConnector{}})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/enterprise-connector/get?organizationId=org-1&provider=apigo", ""},
		{http.MethodPost, "/api/v1/enterprise-connector/save", `{"organizationId":"org-1","provider":"apigo","region":"global","appId":"retired","externalTenantId":"","publicBaseUrl":"https://fusion.example","loginEnabled":true,"contentEnabled":false,"autoProvision":false,"expectedRevision":0}`},
		{http.MethodGet, "/api/v1/enterprise-connector/message-status?organizationId=org-1&provider=apigo", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := serve(handler, tc.method, tc.path, tc.body, admin, "retired-provider")
			if response.Code != http.StatusBadRequest {
				t.Fatalf("retired provider accepted: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
