package runtimeadmin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type fakeResourceUpgrade struct {
	fakeDevelopment
	request developmentenvironment.ResourceUpgradeRequest
	err     error
}

func (f *fakeResourceUpgrade) PlanResourceUpgrade(_ context.Context, principal iam.Principal, id string) (developmentenvironment.ResourceUpgradePlan, error) {
	f.principal, f.lastID = principal, id
	return developmentenvironment.ResourceUpgradePlan{EnvironmentID: "env-1", CatalogRevision: 5}, f.err
}

func (f *fakeResourceUpgrade) UpgradeResources(_ context.Context, principal iam.Principal, request developmentenvironment.ResourceUpgradeRequest) (developmentenvironment.Environment, error) {
	f.principal, f.request = principal, request
	return developmentenvironment.Environment{ID: request.ID, Size: request.Size, CPUMillis: 4000, MemoryMiB: 8192, Status: "stopped", DesiredState: "stopped"}, f.err
}

func TestResourceUpgradeHTTPUsesOwnerAndStrictContract(t *testing.T) {
	service := &fakeResourceUpgrade{}
	handler := New(Services{DevelopmentEnvironments: service})
	plan := httptest.NewRecorder()
	handler.ServeHTTP(plan, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/resource-upgrade-plan", nil))
	if plan.Code != 200 || service.principal.SubjectID != "user-1" || service.lastID != "" || !strings.Contains(plan.Body.String(), `"catalogRevision":5`) {
		t.Fatalf("plan=%d %s", plan.Code, plan.Body.String())
	}
	apply := httptest.NewRecorder()
	handler.ServeHTTP(apply, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/resource-upgrade", []byte(`{"id":"env-1","size":"enhanced","expectedRevision":5}`)))
	if apply.Code != 200 || service.request.ID != "env-1" || service.request.Size != "enhanced" || service.request.ExpectedRevision != 5 || !strings.Contains(apply.Body.String(), `"cpuMillis":4000`) {
		t.Fatalf("upgrade=%d %s request=%+v", apply.Code, apply.Body.String(), service.request)
	}
	for _, payload := range []string{`{}`, `{"id":"env-1","size":"enhanced"}`, `{"id":"env-1","size":"enhanced","expectedRevision":0}`, `{"id":"env-1","size":"enhanced","expectedRevision":-1}`, `{"id":"env-1","size":"enhanced","expectedRevision":5,"workspaceId":"other"}`, `{"id":"env-1","size":" ","expectedRevision":5}`} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/resource-upgrade", []byte(payload)))
		if response.Code != 400 {
			t.Fatalf("payload=%s response=%d %s", payload, response.Code, response.Body.String())
		}
	}
}

func TestResourceUpgradeHTTPErrorMappingAndAvailability(t *testing.T) {
	for _, scenario := range []struct {
		err    error
		code   int
		domain string
	}{
		{developmentenvironment.ErrResourceUpgradePlanChanged, 409, "resource_upgrade_plan_changed"},
		{developmentenvironment.ErrBusy, 409, "busy"},
		{developmentenvironment.ErrInvalid, 400, "invalid"},
		{developmentenvironment.ErrForbidden, 403, "forbidden"},
		{developmentenvironment.ErrNotFound, 404, "not_found"},
		{errors.New("provider credentials must stay private"), 500, "failed"},
	} {
		t.Run(scenario.domain, func(t *testing.T) {
			handler := New(Services{DevelopmentEnvironments: &fakeResourceUpgrade{err: scenario.err}})
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/resource-upgrade", []byte(`{"id":"env-1","size":"enhanced","expectedRevision":5}`)))
			if response.Code != scenario.code || !strings.Contains(response.Body.String(), "development_environment."+scenario.domain) || strings.Contains(response.Body.String(), "credentials") {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
	for _, service := range []DevelopmentEnvironmentService{nil, &fakeDevelopment{}} {
		handler := New(Services{DevelopmentEnvironments: service})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/resource-upgrade-plan", nil))
		if response.Code != 503 {
			t.Fatalf("response=%d", response.Code)
		}
	}
}

func TestResourceUpgradeHTTPRejectsMissingIdentityAndQueryAndUnavailableApply(t *testing.T) {
	for _, operation := range []struct{ method, path string }{{"GET", "/api/v1/development-environment/resource-upgrade-plan"}, {"POST", "/api/v1/development-environment/resource-upgrade"}} {
		handler := New(Services{})
		payload := []byte(`{"id":"env-1","size":"enhanced","expectedRevision":5}`)
		unauthorized := httptest.NewRecorder()
		unauthorizedRequest := httptest.NewRequest(operation.method, operation.path, strings.NewReader(string(payload)))
		unauthorizedRequest.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(unauthorized, unauthorizedRequest)
		if unauthorized.Code != 401 {
			t.Fatalf("unauthorized %s: %d", operation.path, unauthorized.Code)
		}
		query := httptest.NewRecorder()
		handler.ServeHTTP(query, authenticatedRequest(operation.method, operation.path+"?workspaceId=forbidden", payload))
		if query.Code != 400 {
			t.Fatalf("unexpected query %s: %d", operation.path, query.Code)
		}
		unavailable := httptest.NewRecorder()
		handler.ServeHTTP(unavailable, authenticatedRequest(operation.method, operation.path, payload))
		if unavailable.Code != 503 {
			t.Fatalf("unavailable %s: %d", operation.path, unavailable.Code)
		}
		failed := httptest.NewRecorder()
		handler = New(Services{DevelopmentEnvironments: &fakeResourceUpgrade{err: developmentenvironment.ErrBusy}})
		handler.ServeHTTP(failed, authenticatedRequest(operation.method, operation.path, payload))
		if failed.Code != 409 {
			t.Fatalf("domain failure %s: %d", operation.path, failed.Code)
		}
	}
}
