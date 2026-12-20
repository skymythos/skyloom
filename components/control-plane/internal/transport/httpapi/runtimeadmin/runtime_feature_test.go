package runtimeadmin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

type fakeBrowserFeature struct {
	*fakeDevelopment
	subject, id string
	input       development.BrowserFeatureCommand
	err         error
}

func (f *fakeBrowserFeature) BrowserFeature(_ context.Context, p identity.Principal, id string) (runtimefeature.Status, error) {
	f.subject, f.id = p.SubjectID, id
	return runtimefeature.Status{ID: "browser", Revision: 1, State: "not_installed", Mode: runtimefeature.ModeHeadless}, f.err
}
func (f *fakeBrowserFeature) ControlBrowserFeature(_ context.Context, p identity.Principal, input development.BrowserFeatureCommand) (runtimefeature.Status, error) {
	f.subject, f.id, f.input = p.SubjectID, input.ID, input
	return runtimefeature.Status{ID: "browser", Revision: 2, State: "starting"}, f.err
}

func TestOptionalFeatureFailuresPreserveHTTPContracts(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
		code   string
	}{
		{development.ErrRuntimeFeatureUnsupported, 503, "runtime_feature.unsupported"},
		{development.ErrRuntimeFeatureUnavailable, 503, "runtime_feature.unavailable"},
		{development.ErrRuntimeFeatureConflict, 409, "runtime_feature.conflict"},
		{development.ErrInvalid, 400, "development_environment.invalid"},
	} {
		handler := New(Services{DevelopmentEnvironments: &fakeBrowserFeature{fakeDevelopment: &fakeDevelopment{}, err: test.err}})
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			path, payload := "/api/v1/development-environment/browser-feature?id=one", []byte(nil)
			if method == http.MethodPost {
				path, payload = "/api/v1/development-environment/browser-feature-control", []byte(`{"id":"one","action":"enable","operationId":"one","expectedRevision":1}`)
			}
			writer := httptest.NewRecorder()
			handler.ServeHTTP(writer, authenticatedRequest(method, path, payload))
			if writer.Code != test.status || !strings.Contains(writer.Body.String(), test.code) {
				t.Fatalf("%s: %d %s", method, writer.Code, writer.Body.String())
			}
		}
	}
}

func TestOptionalFeatureRequestGuards(t *testing.T) {
	handler := New(Services{DevelopmentEnvironments: &fakeDevelopment{}})
	for _, test := range []struct {
		method, path  string
		body          []byte
		authenticated bool
		status        int
	}{
		{http.MethodGet, "/api/v1/development-environment/browser-feature", nil, true, 400},
		{http.MethodPost, "/api/v1/development-environment/browser-feature-control?extra=true", []byte(`{}`), true, 400},
		{http.MethodPost, "/api/v1/development-environment/browser-feature-control", []byte(`{"id":"one","action":"enable","operationId":"one","expectedRevision":1}`), false, 401},
		{http.MethodPost, "/api/v1/development-environment/browser-feature-control", []byte(`{"id":"one","action":"enable","operationId":"one","expectedRevision":1}`), true, 503},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(string(test.body)))
		request.Header.Set("Content-Type", "application/json")
		if test.authenticated {
			request = authenticatedRequest(test.method, test.path, test.body)
		}
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, request)
		if writer.Code != test.status {
			t.Fatalf("%s: %d %s", test.path, writer.Code, writer.Body.String())
		}
	}
}

func TestOptionalFeatureHTTPQueryAndCommandUseAuthenticatedSubject(t *testing.T) {
	service := &fakeBrowserFeature{fakeDevelopment: &fakeDevelopment{}}
	handler := New(Services{DevelopmentEnvironments: service})
	for _, path := range []string{"/api/v1/development-environment/browser-feature?id=dev-one", "/api/v1/development-environment/browser-feature-control"} {
		method := http.MethodGet
		var body []byte
		if strings.HasSuffix(path, "control") {
			method, body = http.MethodPost, []byte(`{"id":"dev-one","action":"enable","operationId":"one","expectedRevision":1,"mode":"headed"}`)
		} else {
			body = nil
		}
		request := authenticatedRequest(method, path, body)
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, request)
		if writer.Code != 200 || service.subject == "" || service.id != "dev-one" {
			t.Fatalf("%s => %d %s", path, writer.Code, writer.Body.String())
		}
		// 状态与命令共用同一 contract，mode 直接透传 JSON。
		if method == http.MethodGet && !strings.Contains(writer.Body.String(), `"mode":"headless"`) {
			t.Fatalf("status mode missing: %s", writer.Body.String())
		}
	}
	if service.input.OperationID != "one" || service.input.ExpectedRevision != 1 || service.input.Mode != runtimefeature.ModeHeaded {
		t.Fatal("command fields missing")
	}
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/api/v1/development-environment/browser-feature?id=dev-one", nil))
	if writer.Code != 401 {
		t.Fatal("anonymous query accepted")
	}
}

func TestOptionalFeatureOldRuntimeAndStrictBody(t *testing.T) {
	handler := New(Services{DevelopmentEnvironments: &fakeDevelopment{}})
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/browser-feature?id=old", nil))
	if writer.Code != 503 || !strings.Contains(writer.Body.String(), "runtime_feature.unsupported") {
		t.Fatal("old runtime looked uninstalled")
	}
	writer = httptest.NewRecorder()
	handler.ServeHTTP(writer, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/browser-feature-control", []byte(`{"id":"one","action":"enable","url":"https://arbitrary.invalid"}`)))
	if writer.Code != 400 {
		t.Fatal("unknown request fields accepted")
	}
}
