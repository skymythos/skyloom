package runtimeadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestRoutesCoverRuntimeAdminMigrationMatrixSlice(t *testing.T) {
	handler := New(Services{})
	want := map[string]string{
		"/api/v1/development-environment/resource-upgrade-plan":   "GET",
		"/api/v1/development-environment/resource-upgrade":        "POST",
		"/api/v1/development-environment/browser-feature":         "GET",
		"/api/v1/development-environment/browser-feature-control": "POST",
		"/api/v1/development-environment/metrics":                 "GET",
		"/api/v1/development-environment/list":                    "GET",
		"/api/v1/development-environment/get":                     "GET",
		"/api/v1/development-environment/create":                  "POST",
		"/api/v1/development-environment/delete":                  "POST",
		"/api/v1/development-environment/start":                   "POST",
		"/api/v1/development-environment/stop":                    "POST",
		"/api/v1/development-environment/restore":                 "POST",
		"/api/v1/development-environment/purge":                   "POST",
		"/api/v1/development-environment/idle-policy":             "POST",
		"/api/v1/development-environment/upgrade-plan":            "GET",
		"/api/v1/development-environment/upgrade":                 "POST",
		"/api/v1/development-environment/service-health-recheck":  "POST",
		"/api/v1/development-environment/artifact-installations":  "GET",
		"/api/v1/development-environment/artifact-install":        "POST",
		"/api/v1/serverless/function-list":                        "GET", "/api/v1/serverless/function-save": "POST", "/api/v1/serverless/function-delete": "POST",
		"/api/v1/serverless/trigger-list": "GET", "/api/v1/serverless/trigger-save": "POST", "/api/v1/serverless/trigger-delete": "POST",
		"/api/v1/serverless/invoke": "POST", "/api/v1/serverless/invocation-list": "GET", "/api/v1/serverless/trigger-invoke": "POST",
		"/api/v1/agent-runtime/list": "GET", "/api/v1/agent-runtime/catalog": "GET", "/api/v1/agent-runtime/get": "GET",
		"/api/v1/sandbox-access/issue": "POST",
	}
	routes := handler.routes()
	if len(routes) != len(want) {
		t.Fatalf("route count = %d, want %d", len(routes), len(want))
	}
	for path, method := range want {
		if route, ok := routes[path]; !ok || route.method != method {
			t.Errorf("route %s = %#v, want %s", path, route, method)
		}
	}
}

func TestDevelopmentEnvironmentArtifactInstallationRoutesUsePrincipalAndStrictContracts(t *testing.T) {
	updatedAt := time.Date(2026, time.September, 9, 8, 0, 0, 0, time.UTC)
	installation := artifactruntime.Installation{OperationID: "install-1", Status: artifactruntime.InstallationInstalled, Artifacts: []artifactruntime.Binding{{Kind: "skill", ID: "scope:workspace:skill:review", Version: "1.0.0", TemplateVersion: "v1"}}, UpdatedAt: updatedAt}
	service := &fakeDevelopment{installations: []artifactruntime.Installation{installation}, installation: installation}
	handler := New(Services{DevelopmentEnvironments: service})
	list := httptest.NewRecorder()
	handler.ServeHTTP(list, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/artifact-installations?id=dev-1", nil))
	if list.Code != http.StatusOK || service.lastID != "dev-1" || service.principal.SubjectID != "user-1" {
		t.Fatalf("list installation response=%d body=%s service=%#v", list.Code, list.Body.String(), service)
	}
	var listEnvelope struct {
		Data artifactruntime.InstallationList `json:"data"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listEnvelope); err != nil || len(listEnvelope.Data.Installations) != 1 || listEnvelope.Data.Installations[0].OperationID != "install-1" {
		t.Fatalf("list installation envelope=%#v err=%v", listEnvelope, err)
	}
	install := httptest.NewRecorder()
	body := []byte(`{"id":"dev-1","workspaceId":"workspace-a","operationId":"install-1","artifacts":[{"kind":"skill","id":"scope:workspace:skill:review","version":"1.0.0","templateVersion":"v1"}]}`)
	handler.ServeHTTP(install, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/artifact-install", body))
	if install.Code != http.StatusOK || service.installRequest.WorkspaceID != "workspace-a" || service.installRequest.OperationID != "install-1" || len(service.installRequest.Artifacts) != 1 {
		t.Fatalf("install response=%d body=%s request=%#v", install.Code, install.Body.String(), service.installRequest)
	}
	for _, target := range []struct{ method, path string }{{http.MethodGet, "/api/v1/development-environment/artifact-installations"}, {http.MethodGet, "/api/v1/development-environment/artifact-installations?id=dev-1&extra=x"}, {http.MethodPost, "/api/v1/development-environment/artifact-install?extra=x"}} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(target.method, target.path, body))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s %s status=%d want 400", target.method, target.path, recorder.Code)
		}
	}
}

func TestDevelopmentEnvironmentListPaginatesWithExactTotal(t *testing.T) {
	handler := New(Services{DevelopmentEnvironments: &fakeDevelopment{items: []developmentenvironment.Environment{
		{ID: "one"},
		{ID: "two"},
		{ID: "three", PodIP: "10.0.0.8", ManagedServices: []developmentenvironment.ManagedService{
			{ID: "workspace-api", DisplayName: "Workspace API", Port: 8081, Protocol: "http", Exposure: "internal", UserVisible: true, Health: developmentenvironment.ManagedServiceHealth{State: developmentenvironment.ManagedServiceHealthHealthy}},
		}},
	}}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/list?page=2&size=2", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var result struct {
		Code  string                               `json:"code"`
		Data  []developmentenvironment.Environment `json:"data"`
		Total int                                  `json:"total"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code != "ok" || result.Total != 3 || len(result.Data) != 1 || result.Data[0].ID != "three" {
		t.Fatalf("response = %#v", result)
	}
	if len(result.Data[0].ManagedServices) != 1 || result.Data[0].ManagedServices[0].Health.State != developmentenvironment.ManagedServiceHealthHealthy || bytes.Contains(recorder.Body.Bytes(), []byte(`"podIp"`)) {
		t.Fatalf("managed service response leaked or omitted fields: %s", recorder.Body.String())
	}
}

func TestDevelopmentEnvironmentPersonalLifecycleRoutesUsePrincipalNotWorkspace(t *testing.T) {
	idleTimeout := 45
	service := &fakeDevelopment{value: developmentenvironment.Environment{ID: "dev-1", OwnerID: "user-1"}}
	handler := New(Services{DevelopmentEnvironments: service})
	cases := []struct {
		name   string
		path   string
		body   string
		status int
	}{
		{name: "get", path: "/api/v1/development-environment/get", status: http.StatusOK},
		{name: "create", path: "/api/v1/development-environment/create", body: `{"name":"personal-dev","size":"standard","imageTemplateId":"default","idleTimeoutMinutes":45}`, status: http.StatusCreated},
		{name: "start", path: "/api/v1/development-environment/start", body: `{"id":"dev-1"}`, status: http.StatusAccepted},
		{name: "stop", path: "/api/v1/development-environment/stop", body: `{"id":"dev-1"}`, status: http.StatusAccepted},
		{name: "delete", path: "/api/v1/development-environment/delete", body: `{"id":"dev-1"}`, status: http.StatusOK},
		{name: "restore", path: "/api/v1/development-environment/restore", body: `{"id":"dev-1"}`, status: http.StatusAccepted},
		{name: "purge", path: "/api/v1/development-environment/purge", body: `{"id":"dev-1","confirmation":"personal-dev"}`, status: http.StatusOK},
		{name: "idle policy accepts null", path: "/api/v1/development-environment/idle-policy", body: `{"id":"dev-1","idleTimeoutMinutes":null}`, status: http.StatusOK},
		{name: "service health recheck", path: "/api/v1/development-environment/service-health-recheck", body: `{"id":"dev-1"}`, status: http.StatusOK},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			method := http.MethodPost
			if test.name == "get" {
				method = http.MethodGet
			}
			handler.ServeHTTP(recorder, authenticatedRequest(method, test.path, []byte(test.body)))
			if recorder.Code != test.status {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
		})
	}
	if service.principal.SubjectID != "user-1" || service.created.Name != "personal-dev" || service.created.IdleTimeoutMinutes == nil || *service.created.IdleTimeoutMinutes != idleTimeout || service.lastID != "dev-1" || service.purged.Confirmation != "personal-dev" || service.idleTimeout != nil {
		t.Fatalf("service calls = %#v", service)
	}
}

func TestDevelopmentEnvironmentUpgradeRoutesUsePrincipalAndStrictContract(t *testing.T) {
	service := &fakeDevelopment{
		value:       developmentenvironment.Environment{ID: "dev-1", OwnerID: "user-1"},
		upgradePlan: developmentenvironment.RuntimeUpgradePlan{EnvironmentID: "dev-1", CurrentImage: "registry.example/old@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TargetImage: "registry.example/new@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", TargetRevision: "9", UpgradeAvailable: true},
	}
	handler := New(Services{DevelopmentEnvironments: service})
	plan := httptest.NewRecorder()
	handler.ServeHTTP(plan, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/upgrade-plan", nil))
	if plan.Code != http.StatusOK || service.principal.SubjectID != "user-1" || service.lastID != "" {
		t.Fatalf("plan status=%d body=%s service=%#v", plan.Code, plan.Body.String(), service)
	}
	var planEnvelope struct {
		Data developmentenvironment.RuntimeUpgradePlan `json:"data"`
	}
	if err := json.Unmarshal(plan.Body.Bytes(), &planEnvelope); err != nil || !planEnvelope.Data.UpgradeAvailable || planEnvelope.Data.TargetRevision != "9" {
		t.Fatalf("plan envelope=%#v err=%v", planEnvelope, err)
	}
	upgrade := httptest.NewRecorder()
	body := []byte(`{"id":"dev-1","targetImage":"registry.example/new@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","targetRevision":"9"}`)
	handler.ServeHTTP(upgrade, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/upgrade", body))
	if upgrade.Code != http.StatusOK || service.upgradeID != "dev-1" || service.targetImage == "" || service.targetRevision != "9" || service.principal.SubjectID != "user-1" {
		t.Fatalf("upgrade status=%d body=%s service=%#v", upgrade.Code, upgrade.Body.String(), service)
	}
	for _, target := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/development-environment/upgrade-plan?workspaceId=w", ""},
		{http.MethodPost, "/api/v1/development-environment/upgrade", `{"id":"dev-1","targetImage":"x","targetRevision":"9","extra":true}`},
		{http.MethodPost, "/api/v1/development-environment/upgrade", `{"id":"","targetImage":"x","targetRevision":"9"}`},
		{http.MethodPost, "/api/v1/development-environment/upgrade", `{"id":"dev-1","targetImage":"","targetRevision":"9"}`},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(target.method, target.path, []byte(target.body)))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s %s status=%d body=%s", target.method, target.path, recorder.Code, recorder.Body.String())
		}
	}
	service.upgradeErr = developmentenvironment.ErrRuntimeUpgradePlanChanged
	conflict := httptest.NewRecorder()
	handler.ServeHTTP(conflict, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/upgrade", body))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("plan drift status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	assertCode(t, conflict, "development_environment.upgrade_plan_changed")
}

func TestDevelopmentEnvironmentPersonalRoutesRejectWorkspaceID(t *testing.T) {
	handler := New(Services{DevelopmentEnvironments: &fakeDevelopment{}})
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: "/api/v1/development-environment/list?workspaceId=w"},
		{method: http.MethodGet, path: "/api/v1/development-environment/get?workspaceId=w"},
		{method: http.MethodPost, path: "/api/v1/development-environment/create?workspaceId=w", body: `{"name":"personal-dev","size":"standard","imageTemplateId":"default","idleTimeoutMinutes":null}`},
		{method: http.MethodPost, path: "/api/v1/development-environment/start", body: `{"id":"dev-1","workspaceId":"w"}`},
		{method: http.MethodPost, path: "/api/v1/development-environment/idle-policy", body: `{"id":"dev-1"}`},
		{method: http.MethodPost, path: "/api/v1/development-environment/purge", body: `{"confirmation":"personal-dev"}`},
	}
	for _, test := range cases {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, authenticatedRequest(test.method, test.path, []byte(test.body)))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			assertCode(t, recorder, "request.invalid")
		})
	}
}

func TestServerlessInvokeUsesAcceptedEnvelope(t *testing.T) {
	service := &fakeServerless{invocation: serverless.Invocation{ID: "inv-1"}}
	handler := New(Services{Serverless: service})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/serverless/invoke", []byte(`{"workspaceId":"w","functionId":"fn","inputs":{}}`)))
	if recorder.Code != http.StatusAccepted || service.invoked.WorkspaceID != "w" {
		t.Fatalf("status = %d invoked = %#v body = %s", recorder.Code, service.invoked, recorder.Body.String())
	}
	assertCode(t, recorder, "ok")
}

func TestAgentRuntimeCatalogRequiresTrustedPrincipal(t *testing.T) {
	handler := New(Services{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/agent-runtime/catalog", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
	assertCode(t, recorder, "auth.unauthenticated")
}

func TestAgentRuntimeCatalogAdvertisesPlanningModes(t *testing.T) {
	handler := New(Services{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/agent-runtime/catalog", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Data []struct {
			RuntimeID               string `json:"runtimeId"`
			RequiresTokenCapacities bool   `json:"requiresTokenCapacities"`
			WorkModes               []struct {
				ID string `json:"id"`
			} `json:"workModes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	wantModes := map[string][]string{
		"pi":       {"default", "plan"},
		"codex":    {"default", "plan"},
		"deepseek": {"default"},
	}
	if len(envelope.Data) != len(wantModes) {
		t.Fatalf("catalog=%s", recorder.Body.String())
	}
	seen := make(map[string]bool, len(envelope.Data))
	for _, item := range envelope.Data {
		if item.RequiresTokenCapacities != agentruntime.RequiresTokenCapacities(item.RuntimeID) {
			t.Fatalf("runtime capacity requirement missing: %+v", item)
		}
		want, known := wantModes[item.RuntimeID]
		if !known || seen[item.RuntimeID] {
			t.Fatalf("unexpected or duplicate runtime %q in catalog=%s", item.RuntimeID, recorder.Body.String())
		}
		seen[item.RuntimeID] = true
		if len(item.WorkModes) != len(want) {
			t.Fatalf("runtime %s modes=%#v, want=%#v", item.RuntimeID, item.WorkModes, want)
		}
		for index, mode := range item.WorkModes {
			if mode.ID != want[index] {
				t.Fatalf("runtime %s modes=%#v, want=%#v", item.RuntimeID, item.WorkModes, want)
			}
		}
	}
}

func TestSandboxAccessIsNormalizedIntoQueryCommandEnvelope(t *testing.T) {
	handler := New(Services{SandboxAccess: fakeSandboxIssuer{}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/sandbox-access/issue", []byte(`{"workspaceId":"w","taskId":"task-1","app":"agent"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var result struct {
		Code string `json:"code"`
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code != "ok" || result.Data.URL == "" {
		t.Fatalf("response = %#v", result)
	}
}

func authenticatedRequest(method, target string, body []byte) *http.Request {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
	return request.WithContext(iam.WithPrincipal(request.Context(), principal))
}
func assertCode(t *testing.T, recorder *httptest.ResponseRecorder, want string) {
	t.Helper()
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != want {
		t.Fatalf("code = %q, want %q; body = %s", envelope.Code, want, recorder.Body.String())
	}
}

type fakeDevelopment struct {
	items          []developmentenvironment.Environment
	value          developmentenvironment.Environment
	principal      iam.Principal
	created        developmentenvironment.CreateRequest
	lastID         string
	purged         developmentenvironment.PurgeRequest
	idleTimeout    *int
	installations  []artifactruntime.Installation
	installation   artifactruntime.Installation
	installRequest developmentenvironment.InstallArtifactsRequest
	upgradePlan    developmentenvironment.RuntimeUpgradePlan
	upgradeID      string
	targetImage    string
	targetRevision string
	upgradeErr     error
}

func (f *fakeDevelopment) List(_ context.Context, principal iam.Principal) ([]developmentenvironment.Environment, error) {
	f.principal = principal
	return f.items, nil
}
func (f *fakeDevelopment) Get(_ context.Context, principal iam.Principal) (developmentenvironment.Environment, error) {
	f.principal = principal
	return f.value, nil
}
func (f *fakeDevelopment) Create(_ context.Context, principal iam.Principal, request developmentenvironment.CreateRequest) (developmentenvironment.Environment, error) {
	f.principal, f.created = principal, request
	return f.value, nil
}
func (f *fakeDevelopment) Delete(_ context.Context, principal iam.Principal, id string) (developmentenvironment.Environment, error) {
	f.principal, f.lastID = principal, id
	return f.value, nil
}
func (f *fakeDevelopment) Start(_ context.Context, principal iam.Principal, id string) (developmentenvironment.Environment, error) {
	f.principal, f.lastID = principal, id
	return f.value, nil
}
func (f *fakeDevelopment) Stop(_ context.Context, principal iam.Principal, id string) (developmentenvironment.Environment, error) {
	f.principal, f.lastID = principal, id
	return f.value, nil
}
func (f *fakeDevelopment) Restore(_ context.Context, principal iam.Principal, id string) (developmentenvironment.Environment, error) {
	f.principal, f.lastID = principal, id
	return f.value, nil
}
func (f *fakeDevelopment) Purge(_ context.Context, principal iam.Principal, request developmentenvironment.PurgeRequest) error {
	f.principal, f.purged = principal, request
	return nil
}
func (f *fakeDevelopment) SetIdlePolicy(_ context.Context, principal iam.Principal, id string, minutes *int) (developmentenvironment.Environment, error) {
	f.principal, f.lastID, f.idleTimeout = principal, id, minutes
	return f.value, nil
}
func (f *fakeDevelopment) PlanRuntimeUpgrade(_ context.Context, principal iam.Principal, id string) (developmentenvironment.RuntimeUpgradePlan, error) {
	f.principal, f.lastID = principal, id
	return f.upgradePlan, nil
}
func (f *fakeDevelopment) UpgradeRuntimeTo(_ context.Context, principal iam.Principal, id, targetImage, targetRevision string) (developmentenvironment.Environment, error) {
	f.principal, f.upgradeID, f.targetImage, f.targetRevision = principal, id, targetImage, targetRevision
	return f.value, f.upgradeErr
}
func (f *fakeDevelopment) RecheckManagedServices(_ context.Context, principal iam.Principal, id string) (developmentenvironment.Environment, error) {
	f.principal, f.lastID = principal, id
	return f.value, nil
}
func (f *fakeDevelopment) ListArtifactInstallations(_ context.Context, principal iam.Principal, id string) ([]artifactruntime.Installation, error) {
	f.principal, f.lastID = principal, id
	return f.installations, nil
}
func (f *fakeDevelopment) InstallArtifacts(_ context.Context, principal iam.Principal, request developmentenvironment.InstallArtifactsRequest) (artifactruntime.Installation, error) {
	f.principal, f.installRequest = principal, request
	return f.installation, nil
}

type fakeServerless struct {
	invocation serverless.Invocation
	invoked    serverless.InvokeRequest
}

func (*fakeServerless) ListFunctions(context.Context, iam.Principal, string) ([]serverless.Function, error) {
	return nil, nil
}
func (*fakeServerless) SaveFunction(context.Context, iam.Principal, serverless.SaveFunctionRequest) (serverless.Function, error) {
	return serverless.Function{}, nil
}
func (*fakeServerless) DeleteFunction(context.Context, iam.Principal, string, string, uint64) error {
	return nil
}
func (*fakeServerless) ListTriggers(context.Context, iam.Principal, string) ([]serverless.Trigger, error) {
	return nil, nil
}
func (*fakeServerless) SaveTrigger(context.Context, iam.Principal, serverless.SaveTriggerRequest) (serverless.Trigger, error) {
	return serverless.Trigger{}, nil
}
func (*fakeServerless) DeleteTrigger(context.Context, iam.Principal, string, string, uint64) error {
	return nil
}
func (f *fakeServerless) Invoke(_ context.Context, _ iam.Principal, req serverless.InvokeRequest) (serverless.Invocation, error) {
	f.invoked = req
	return f.invocation, nil
}
func (*fakeServerless) InvokeTrigger(context.Context, iam.Principal, string, string, map[string]string) (serverless.Invocation, error) {
	return serverless.Invocation{}, nil
}
func (*fakeServerless) ListInvocations(context.Context, iam.Principal, string) ([]serverless.Invocation, error) {
	return nil, nil
}

var _ RuntimeService = (*fakeRuntime)(nil)

type fakeRuntime struct{}

func (*fakeRuntime) ListRuntimeInstances(context.Context, string) ([]taskcontract.RuntimeInstance, error) {
	return nil, nil
}
func (*fakeRuntime) GetRuntimeInstance(context.Context, string, string) (taskcontract.RuntimeInstance, error) {
	return taskcontract.RuntimeInstance{}, nil
}

type fakeSandboxIssuer struct{}

func (fakeSandboxIssuer) IssueLaunch(context.Context, iam.Principal, string, string, sandboxaccessv1.SandboxApp, string, string) (sandboxaccess.Launch, error) {
	return sandboxaccess.Launch{URL: "https://sandbox.example/_auth#token=redacted", ExpiresAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}, nil
}

func TestRetiredSSHKeyRoutesAndCreateFieldAreRejected(t *testing.T) {
	handler := New(Services{DevelopmentEnvironments: &fakeDevelopment{}})
	for _, route := range []struct{ method, path string }{{http.MethodGet, "ssh-key-list"}, {http.MethodPost, "ssh-key-create"}, {http.MethodPost, "ssh-key-delete"}} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(route.method, "/api/v1/development-environment/"+route.path, []byte(`{}`)))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("retired %s returned %d", route.path, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/create", []byte(`{"name":"web-only","size":"standard","imageTemplateId":"default","idleTimeoutMinutes":60,"sshPublicKeyId":"legacy-key"}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("obsolete SSH field returned %d: %s", recorder.Code, recorder.Body.String())
	}
}
