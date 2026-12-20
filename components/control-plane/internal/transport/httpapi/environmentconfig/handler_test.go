package environmentconfighttp

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type cipher struct{}

func (cipher) Wrap(_ context.Context, v, a []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(append(append(a, 0), v...)), nil
}
func (cipher) Unwrap(_ context.Context, _ string, v string, a []byte) ([]byte, error) {
	raw, _ := base64.StdEncoding.DecodeString(v)
	return raw[len(a)+1:], nil
}
func (cipher) Version() string { return "v1" }

type authorizer struct{}

func (authorizer) AuthorizeArtifact(context.Context, iam.Principal, environmentconfig.ArtifactRef, environmentconfig.Action) error {
	return nil
}
func principal() iam.Principal {
	return iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RolePlatformAdmin}}
}

func TestUseSnapshotNeverReturnsEscapedSecret(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, _ := environmentconfig.New(repo, cipher{}, authorizer{})
	p := principal()
	env, _ := service.SaveEnvironment(t.Context(), p, environmentconfig.SaveEnvironmentRequest{Environment: environmentconfig.Environment{Name: "Prod"}})
	secret := "line 1\n\"quoted\""
	_, _ = service.SavePlatformValue(t.Context(), p, environmentconfig.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: secret})
	tpl, _ := service.SaveTemplate(t.Context(), p, environmentconfig.SaveTemplateRequest{ArtifactKind: environmentconfig.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "1.0.0", Content: []byte(`{"token":"{{platform.TOKEN}}"}`), PlatformKeys: []string{"TOKEN"}})
	_, _ = service.Publish(t.Context(), p, environmentconfig.PublishRequest{ArtifactKind: environmentconfig.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "1.0.0", Version: "v1", ExpectedRevision: tpl.Revision})
	body := []byte(`{"artifactKind":"agent","artifactId":"agent","artifactVersion":"1.0.0","templateVersion":"v1","environmentId":"` + env.ID + `"}`)
	request := httptest.NewRequest(http.MethodPost, prefix+"use-snapshots", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "use-1")
	request = request.WithContext(iam.WithPrincipal(request.Context(), p))
	recorder := httptest.NewRecorder()
	New(service).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "line 1") || strings.Contains(recorder.Body.String(), "quoted") {
		t.Fatalf("secret leaked: %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "••••••••") || !strings.Contains(recorder.Body.String(), `"useId":"use-1"`) {
		t.Fatalf("unexpected projection: %s", recorder.Body.String())
	}
}

func TestCommandsRequireIdempotencyAndTrustedPrincipal(t *testing.T) {
	handler := New(nil)
	request := httptest.NewRequest(http.MethodPost, prefix+"preview", strings.NewReader(`{}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing idempotency status=%d", recorder.Code)
	}
	request = httptest.NewRequest(http.MethodGet, prefix+"environments", nil)
	recorder = httptest.NewRecorder()
	New(&fakeService{}).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d", recorder.Code)
	}
}

type fakeService struct{ Service }

// usage 是实现了使用方查询的仓库，New 会自动安装它。
type usage struct {
	environmentconfig.Repository
	users []environmentconfig.EnvironmentUser
	envID string
}

func (u *usage) EnvironmentUsers(context.Context, string, string) ([]environmentconfig.EnvironmentUser, error) {
	return u.users, nil
}

// WorkspaceEnvironmentUsers 把同一组使用方记到 envID 上。
func (u *usage) WorkspaceEnvironmentUsers(context.Context, string, []string) (map[string][]environmentconfig.EnvironmentUser, error) {
	return map[string][]environmentconfig.EnvironmentUser{u.envID: u.users}, nil
}

func serve(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, prefix+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "key-"+path)
	request = request.WithContext(iam.WithPrincipal(request.Context(), principal()))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestDeleteOfUsedEnvironmentReturnsUsers(t *testing.T) {
	used := &usage{Repository: sandboxprofiletest.NewMemoryRepository(), users: []environmentconfig.EnvironmentUser{{Kind: environmentconfig.UserKindFlow, ID: "flow-1", Name: "Daily", StepIDs: []string{"a"}}}}
	service, _ := environmentconfig.New(used, cipher{}, authorizer{})
	env, err := service.SaveEnvironment(t.Context(), principal(), environmentconfig.SaveEnvironmentRequest{Environment: environmentconfig.Environment{WorkspaceID: "w", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	used.envID = env.ID
	handler := New(service)
	if recorder := serve(t, handler, http.MethodGet, "environments?workspaceId=w", ""); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), env.ID) {
		t.Fatalf("list status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder := serve(t, handler, http.MethodPost, "environments/save", `{"unknown":true}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid save status=%d", recorder.Code)
	}
	if recorder := serve(t, handler, http.MethodPost, "environments/save", `{"environment":{"workspaceId":"w","name":"Stage"}}`); recorder.Code != http.StatusOK {
		t.Fatalf("save status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder := serve(t, handler, http.MethodGet, "environments/used-by?environmentId="+env.ID, "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"stepIds":["a"]`) {
		t.Fatalf("used-by status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder = serve(t, handler, http.MethodGet, "environments/used-by", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("used-by without id status=%d", recorder.Code)
	}
	recorder = serve(t, handler, http.MethodGet, "environments/details?workspaceId=w", "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"environmentId":"`+env.ID+`"`) || !strings.Contains(recorder.Body.String(), `"users":[{"kind":"flow","id":"flow-1"`) {
		t.Fatalf("details status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder = serve(t, handler, http.MethodGet, "environments/details", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("details without workspace status=%d", recorder.Code)
	}
	deleteBody := `{"environmentId":"` + env.ID + `","expectedRevision":1}`
	recorder = serve(t, handler, http.MethodPost, "environments/delete", deleteBody)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), `"code":"environment.in_use"`) || !strings.Contains(recorder.Body.String(), `"id":"flow-1"`) {
		t.Fatalf("delete status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	used.users = nil
	if recorder = serve(t, handler, http.MethodPost, "environments/delete", deleteBody); recorder.Code != http.StatusOK {
		t.Fatalf("unused delete status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

type missingCapabilityCatalog struct{}

func (missingCapabilityCatalog) ResolveCapability(context.Context, iam.Principal, string, automation.CapabilityRef) (environmentconfig.ResolvedCapability, error) {
	return environmentconfig.ResolvedCapability{}, environmentconfig.ErrCapabilityNotFound
}

func TestSaveEnvironmentReturnsCapabilityNotFoundCode(t *testing.T) {
	service, _ := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	if err := service.SetCapabilityResolver(missingCapabilityCatalog{}); err != nil {
		t.Fatal(err)
	}
	recorder := serve(t, New(service), http.MethodPost, "environments/save",
		`{"environment":{"workspaceId":"w","name":"Prod","capabilities":[{"kind":"mcp","ref":"mcp/6c081894-83c7-454f-bf23-6de31fb75cc9@0.0.0-save.2"}]}}`)
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"code":"environment_config.capability_not_found"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
