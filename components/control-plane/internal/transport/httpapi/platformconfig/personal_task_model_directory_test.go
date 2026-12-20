package platformconfighttp

import (
	"context"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestPersonalTaskModelDirectoryKeepsOfficialModelsInTheBrowserCatalog(t *testing.T) {
	registry, _ := modelDefaultRegistry(t, true)
	owner := iam.Principal{SubjectID: "owner", Status: iam.UserActive, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}
	other := owner
	other.SubjectID = "other"
	if _, err := registry.SetPersonalModelKey(iam.WithPrincipal(t.Context(), owner), llmgateway.SetCredentialRequest{GatewayID: "personal-openai", APIKey: "fixture-only-key"}); err != nil {
		t.Fatal(err)
	}
	browser := func(p iam.Principal) func(context.Context, *http.Request) (iam.Principal, bool) {
		return func(context.Context, *http.Request) (iam.Principal, bool) { return p, true }
	}
	const endpoint = "/api/v1/model/list-available?workspaceId=workspace-a"
	const personal = endpoint + "&purpose=personal_task"

	for _, test := range []struct {
		name, path string
		request    iam.Principal
		session    func(context.Context, *http.Request) (iam.Principal, bool)
		code       int
		withKey    bool
	}{
		{"standard catalog", endpoint, owner, browser(owner), http.StatusOK, false},
		{"owner browser", personal, owner, browser(owner), http.StatusOK, true},
		{"other browser", personal, other, browser(other), http.StatusOK, false},
		{"non-browser operation", personal, owner, nil, http.StatusForbidden, false},
		{"delegated principal", personal, owner, browser(other), http.StatusForbidden, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := New(Config{LLMGateways: registry, BrowserSession: test.session})
			reply := serve(handler, http.MethodGet, test.path, "", test.request, "")
			if reply.Code != test.code {
				t.Fatalf("status = %d, want %d: %s", reply.Code, test.code, reply.Body.String())
			}
			if test.code != http.StatusOK {
				return
			}
			items := assertEnvelope(t, reply, http.StatusOK, "ok").Data.([]any)
			var hasKey bool
			for _, item := range items {
				model := item.(map[string]any)
				if model["gatewayId"] != "personal-openai" {
					continue
				}
				hasKey = true
				if model["isDefault"] == true {
					t.Fatal("an official model must not become the default")
				}
			}
			if len(items) < 2 || hasKey != test.withKey {
				t.Fatalf("unexpected catalog: %#v", items)
			}
		})
	}
}
