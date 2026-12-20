package environmentconfig_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestGatewayRuntimeRestoresCurrentCredentialsWithoutChangingProvenance(t *testing.T) {
	for _, mode := range []string{"header", "oauth", "query"} {
		t.Run(mode, func(t *testing.T) {
			service, repo, owner, selection := gatewayRotationFixture(t, mode)
			var requests []api.BindingRequest
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q api.BindingRequest
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Error(err)
				}
				requests = append(requests, q)
				id := strings.Repeat("a", 64)
				if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: id, URL: server.URL + "/mcp/" + id, Headers: map[string]string{"Authorization": "Bearer gateway-lease"}}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			client, err := mcpgateway.New(server.URL, "service-token")
			if err != nil {
				t.Fatal(err)
			}
			service.SetMCPGateway(client)
			first, err := service.ResolveRuntime(t.Context(), owner, "workspace", "task:old", selection)
			if err != nil {
				t.Fatal(err)
			}
			saveGatewayCredential(t, service, owner, "rotated-secret", 1)
			if _, err = service.ResolveRuntime(t.Context(), owner, "workspace", "task:new", selection); err != nil {
				t.Fatal(err)
			}
			restored, err := service.ResolveRuntime(t.Context(), owner, "workspace", "task:old", selection)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(first.Snapshots(), restored.Snapshots()) {
				t.Fatal("old task provenance changed")
			}
			for index, want := range []string{"old-secret", "rotated-secret", "rotated-secret"} {
				q := requests[index]
				actual := q.Source.Headers["Authorization"]
				switch mode {
				case "oauth":
					actual = q.Source.Auth.OAuth.ClientSecret
				case "query":
					actual = q.Source.Query["api_key"]
				default:
					want = "Bearer " + want
				}
				if actual != want {
					t.Fatalf("request %d credential=%q want=%q", index, actual, want)
				}
				wantRevision := uint64(2)
				if index == 0 {
					wantRevision = 1
				}
				if q.CredentialRevisions["artifact.TOKEN"] != wantRevision {
					t.Fatalf("stale revision: %+v", q.CredentialRevisions)
				}
			}
			if strings.Contains(string(restored.Configurations[0].Content), "secret") {
				t.Fatal("runtime leaked upstream credential")
			}
			repo.DeleteValue("default", owner.SubjectID, ec.ArtifactMCP, "asset", "TOKEN")
			if _, err = service.ResolveRuntime(t.Context(), owner, "workspace", "task:old", selection); !errors.Is(err, ec.ErrMissingKeys) {
				t.Fatalf("missing current credential restored from snapshot: %v", err)
			}
			if len(requests) != 3 {
				t.Fatal("missing current credential reached gateway")
			}
		})
	}
}

func gatewayRotationFixture(t *testing.T, mode string) (*ec.Service, *sandboxprofiletest.MemoryRepository, iam.Principal, *artifactruntime.Selection) {
	t.Helper()
	repo := sandboxprofiletest.NewMemoryRepository()
	service, err := ec.New(repo, testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"workspace"}}
	source := api.Source{Type: "remote_mcp", URL: "https://upstream.example/mcp", Auth: api.Authentication{Type: mode}}
	switch mode {
	case "oauth":
		source.Auth.OAuth = &api.OAuthConfig{ClientID: "client", ClientSecret: "{{artifact.TOKEN}}"}
	case "query":
		source.Query = map[string]string{"api_key": "{{artifact.TOKEN}}"}
	default:
		source.Headers = map[string]string{"Authorization": "Bearer {{artifact.TOKEN}}"}
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"tools": source}})
	if err != nil {
		t.Fatal(err)
	}
	artifact := ec.ArtifactRef{Kind: ec.ArtifactMCP, ID: "asset", Version: "1"}
	if err = service.SetMCPTemplateSource(staticMCPSource{template: ec.Template{Artifact: artifact, Content: raw, OwnKeys: []string{"TOKEN"}, Revision: 1}, release: ec.Release{Artifact: artifact, Version: "1", Content: raw, OwnKeys: []string{"TOKEN"}, Digest: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal(err)
	}
	saveGatewayCredential(t, service, owner, "old-secret", 0)
	selection := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}}}
	return service, repo, owner, selection
}

func saveGatewayCredential(t *testing.T, service *ec.Service, owner iam.Principal, value string, revision uint64) {
	t.Helper()
	_, err := service.SaveArtifactValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "asset", ArtifactVersion: "1", Key: "TOKEN", Value: value, ExpectedRevision: revision})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCredentialRevisionNamespaces(t *testing.T) {
	actual := ec.CredentialRevisions(ec.UseSnapshot{FrozenValues: []ec.SecretValue{{Key: "TOKEN", Revision: 3}, {ArtifactKind: ec.ArtifactMCP, Key: "TOKEN", Revision: 7}}})
	if !reflect.DeepEqual(actual, map[string]uint64{"platform.TOKEN": 3, "artifact.TOKEN": 7}) {
		t.Fatalf("revision namespaces collide: %v", actual)
	}
}

func TestCurrentMCPSourceChecksEnvironmentAndUsesTemplateVersion(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, err := ec.New(repo, testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example/mcp"}}}`)
	draft, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1", Content: raw})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1", Version: "template-7", ExpectedRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"workspace"}}
	content, revisions, err := ec.CurrentMCPSource(t.Context(), service, owner, "workspace", "default", "legacy", "1", "template-7")
	if err != nil || string(content) != string(raw) || len(revisions) != 0 {
		t.Fatalf("template version ignored: %s %v %v", content, revisions, err)
	}
	if _, _, err = ec.CurrentMCPSource(t.Context(), service, owner, "workspace", "missing", "legacy", "1", "template-7"); !errors.Is(err, ec.ErrNotFound) {
		t.Fatal(err)
	}
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "private", WorkspaceID: "other"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = ec.CurrentMCPSource(t.Context(), service, owner, "workspace", env.ID, "legacy", "1", "template-7"); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("foreign environment accepted: %v", err)
	}
	if _, _, err = ec.CurrentMCPSource(t.Context(), service, owner, "workspace", "default", "legacy", "1", "absent"); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("missing release accepted: %v", err)
	}
}
