package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// fakeUpgrader 记录收到的升级阶段调用。
type fakeUpgrader struct {
	calls     []string
	principal identity.Principal
	err       error
}

func (f *fakeUpgrader) record(stage string, principal identity.Principal) {
	f.calls = append(f.calls, stage)
	f.principal = principal
}

func (f *fakeUpgrader) PlanRuntimeUpgrade(_ context.Context, p identity.Principal, _ string) (developmentenvironment.RuntimeUpgradePlan, error) {
	f.record("plan", p)
	return developmentenvironment.RuntimeUpgradePlan{}, f.err
}

func (f *fakeUpgrader) Stop(_ context.Context, p identity.Principal, _ string) (developmentenvironment.Environment, error) {
	f.record("stop", p)
	return developmentenvironment.Environment{ID: "env-stop"}, f.err
}

func (f *fakeUpgrader) UpgradeRuntime(_ context.Context, p identity.Principal, _ string) (developmentenvironment.Environment, error) {
	f.record("apply", p)
	return developmentenvironment.Environment{ID: "env-apply"}, f.err
}

func (f *fakeUpgrader) Start(_ context.Context, p identity.Principal, _ string) (developmentenvironment.Environment, error) {
	f.record("start", p)
	return developmentenvironment.Environment{ID: "env-start"}, f.err
}

func TestRunDevelopmentEnvironmentUpgradePrintsTheStageResult(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"plan", " stop ", "apply", "start"} {
		t.Run(stage, func(t *testing.T) {
			upgrader := &fakeUpgrader{}
			var out bytes.Buffer
			life := newLifecycle()
			if err := runDevelopmentEnvironmentUpgrade(life, upgrader, " user-a ", stage, &out); err != nil {
				t.Fatalf("upgrade: %v", err)
			}
			if len(upgrader.calls) != 1 || upgrader.calls[0] != strings.TrimSpace(stage) || upgrader.principal.SubjectID != "user-a" {
				t.Fatalf("calls = %v principal = %+v", upgrader.calls, upgrader.principal)
			}
			if !strings.HasSuffix(out.String(), "\n") || !json.Valid(bytes.TrimSpace(out.Bytes())) {
				t.Fatalf("output = %q, want one JSON line", out.String())
			}
			if len(life.stops) != 2 {
				t.Fatalf("stops = %d, want the signal stop and the timeout cancel", len(life.stops))
			}
			life.Close()
		})
	}
}

func TestRunDevelopmentEnvironmentUpgradeFailuresExitWithCodeOne(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stage string
		err   error
	}{
		"unknown stage":   {stage: "rollback"},
		"service failure": {stage: "apply", err: errors.New("apply failed")},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			life := newLifecycle()
			defer life.Close()
			err := runDevelopmentEnvironmentUpgrade(life, &fakeUpgrader{err: tc.err}, "user-a", tc.stage, &out)
			if code, ok := errors.AsType[StartupError](err); !ok || code != 1 {
				t.Fatalf("err = %v, want StartupError(1)", err)
			}
			if out.Len() != 0 {
				t.Fatalf("output = %q, want none", out.String())
			}
		})
	}
	if _, err := runDevelopmentEnvironmentStage(context.Background(), &fakeUpgrader{}, identity.Principal{}, "rollback"); err == nil || !strings.Contains(err.Error(), "plan, stop, apply, or start") {
		t.Fatalf("unknown stage error = %v", err)
	}
}

func testCollabLayer() collabLayer {
	return collabLayer{late: &roleLate{}, tasks: workspaceTasks{interactions: &interactionBundle{lark: &larkInteractionBridge{}}}, lark: larkModule{Hostname: "host-a"}}
}

func testFoundation() foundation {
	return foundation{opts: &Options{GitProxyAddress: ":9999", SandboxGatewayURL: "http://sandbox.test"}, stores: &infra{diagnosticRoot: "/diagnostics", projectMemoryRuntime: &projectMemoryRuntime{}}, cfg: startupConfig{otelRuntime: &observability.OTelRuntime{}, captureObservationContent: true}}
}

func TestCollaborationDependenciesUseTheLayerValues(t *testing.T) {
	t.Parallel()
	f, s, x, c := testFoundation(), services{}, &execution{}, testCollabLayer()
	life := newLifecycle()
	if deps := newWorkspaceDeps(f, s, x, c); deps.git != f.stores.gitRegistry || deps.runtime != nil {
		t.Fatalf("workspace deps = %+v", deps)
	}
	roles := newRoleDeps(life, f, s, x, c)
	if roles.life != life || roles.upgrade || roles.memory != f.stores.projectMemoryRuntime || roles.gitProxyAddress != ":9999" {
		t.Fatalf("role deps = %+v", roles)
	}
	automatic := &roleAutoRuntime{}
	c.late.automatic = automatic
	if *roles.late.automatic != automatic {
		t.Fatal("role late bindings do not read the final runtime")
	}
	if lark := newLarkDependencies(f, s, x, c); lark.Upgrade || lark.Interactions != c.tasks.interactions.lark {
		t.Fatalf("lark deps = %+v", lark)
	}
	sessions := newWorkerDependencies(f, s, x, c)
	if sessions.SandboxGatewayURL != "http://sandbox.test" || sessions.NewWorker == nil {
		t.Fatalf("worker deps = %+v", sessions)
	}
	worker := sessions.Worker
	if worker.WorkerID != "workspace-agent-host-a" || !worker.RequireAgentSessions || !worker.RequireSessionCapabilities || !worker.NativeInteractions || !worker.CaptureObservationContent {
		t.Fatalf("worker config = %+v", worker)
	}
	if worker.RuntimeBudget.MaxModelCalls != 16 || worker.RuntimeBudget.MaxToolCalls != 32 || worker.LeaseTTL.Minutes() != 3 {
		t.Fatalf("worker budget = %+v ttl = %v", worker.RuntimeBudget, worker.LeaseTTL)
	}
}

func TestRoleLateReadsTheFinalValues(t *testing.T) {
	t.Parallel()
	late := &roleLate{}
	readAutomatic := late.currentAutomatic
	automatic := &roleAutoRuntime{}
	late.automatic = automatic
	if readAutomatic() != automatic {
		t.Fatal("late accessors captured early values")
	}
	bindings := late.bindings()
	if *bindings.automatic != automatic {
		t.Fatal("bindings do not point at the holder")
	}
}

// selectedAuthorizations 是只实现 SelectedAuthorization 的自定义连接器服务替身。
type selectedAuthorizations struct {
	customconnector.Service
	err error
}

func (s selectedAuthorizations) SelectedAuthorization(context.Context, identity.Principal, string, string) (customconnector.SelectedConnection, error) {
	return customconnector.SelectedConnection{ID: "connector-a"}, s.err
}

func TestCapabilityConnectorsTreatUnavailableAuthorizationsAsNotAllowed(t *testing.T) {
	t.Parallel()
	cause := errors.New("database down")
	for name, tc := range map[string]struct {
		err     error
		allowed bool
		wantErr error
	}{
		"selected":      {allowed: true},
		"not found":     {err: customconnector.ErrNotFound},
		"authorization": {err: customconnector.ErrAuthorization},
		"forbidden":     {err: customconnector.ErrForbidden},
		"other failure": {err: cause, wantErr: cause},
	} {
		t.Run(name, func(t *testing.T) {
			connectors := newCapabilityConnectors(selectedAuthorizations{err: tc.err}, nil)
			allowed, err := connectors.allow(context.Background(), identity.Principal{}, "ws", "ref")
			if allowed != tc.allowed || !errors.Is(err, tc.wantErr) {
				t.Fatalf("allowed = %v err = %v", allowed, err)
			}
			if connectors.selected == nil || connectors.requires == nil {
				t.Fatal("selected and requires must be wired")
			}
		})
	}
}

// fakeAuthenticator 用固定处理器实现 controlPlaneAuthenticator。
type fakeAuthenticator struct{}

func (fakeAuthenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (fakeAuthenticator) LoginHandler() http.Handler  { return http.NotFoundHandler() }
func (fakeAuthenticator) LogoutHandler() http.Handler { return http.NotFoundHandler() }

func TestAuthAndInternalRoutesSkipMissingServices(t *testing.T) {
	t.Parallel()
	routes := newAuthRoutes(connectorsModule{}, fakeAuthenticator{}, nil)
	if routes.invitations != nil || routes.login == nil || routes.logout == nil || routes.customConnectorCallback == nil {
		t.Fatalf("routes without optional services = %+v", routes)
	}
	routes = newAuthRoutes(connectorsModule{}, fakeAuthenticator{}, &identity.Service{})
	if routes.invitations == nil {
		t.Fatalf("routes with optional services = %+v", routes)
	}
	internal := newInternalRoutes(&execution{platformCLI: http.NotFoundHandler()})
	if internal.capabilities != nil || internal.enterpriseDocs != nil || internal.platformCLI == nil {
		t.Fatalf("internal routes without optional services = %+v", internal)
	}
	internal = newInternalRoutes(&execution{capabilityProvisioner: &capabilityprovisioner.Provisioner{}, enterpriseDocumentBroker: &connectorbroker.Broker{}})
	if internal.capabilities == nil || internal.enterpriseDocs == nil {
		t.Fatalf("internal routes with optional services = %+v", internal)
	}
}

func TestPlatformConfigAndTaskServicesKeepNilInterfacesNil(t *testing.T) {
	t.Parallel()
	f, s, c := testFoundation(), services{}, testCollabLayer()
	_ = newPlatformConfig(f, s, c)
	tasks := newTaskServices(f, &execution{}, c)
	if tasks.IDELauncher != nil || tasks.OwnerQuestions != nil || tasks.IDE == nil {
		t.Fatalf("task services without optional services = %+v", tasks)
	}
	c.sessions.SandboxAccess = &sandboxaccess.Service{}
	c.late.automatic = &roleAutoRuntime{}
	tasks = newTaskServices(f, &execution{}, c)
	if tasks.IDELauncher == nil || tasks.CollaborationRuns == nil || tasks.OwnerQuestions == nil {
		t.Fatalf("task services with optional services = %+v", tasks)
	}
}

func TestBackgroundLoopsKeepNilInterfacesNil(t *testing.T) {
	t.Parallel()
	c := testCollabLayer()
	loops := newRoleLoops(c)
	if loops.automatic != nil {
		t.Fatalf("role loops without runtimes = %+v", loops)
	}
	c.late.automatic = &roleAutoRuntime{}
	if loops = newRoleLoops(c); loops.automatic == nil {
		t.Fatalf("role loops with runtimes = %+v", loops)
	}
	s := services{}
	connectors := newConnectorLoops(s, c)
	if connectors.lark != nil || connectors.documents != nil {
		t.Fatalf("connector loops without services = %+v", connectors)
	}
	s.connectors.documentSyncSched = &documentsync.Scheduler{}
	c.lark.Controller = &imgateway.Controller{}
	if connectors = newConnectorLoops(s, c); connectors.lark == nil || connectors.documents == nil {
		t.Fatalf("connector loops with services = %+v", connectors)
	}
}

func TestNewServerHandlerRoutesHTTPAndIgnoresRetiredProxyUpstream(t *testing.T) {
	t.Parallel()
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	for name, access := range map[string]*sandboxaccess.Service{"plain": nil, "with gRPC": {}} {
		t.Run(name, func(t *testing.T) {
			handler, grpcServer, err := newServerHandler(app, "ftp://retired-gateway", access)
			if err != nil {
				t.Fatal(err)
			}
			if (grpcServer != nil) != (access != nil) {
				t.Fatalf("gRPC server = %v for access %v", grpcServer, access)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if recorder.Code != http.StatusTeapot {
				t.Fatalf("status = %d, want the application handler", recorder.Code)
			}
		})
	}
}

func TestConsoleAndLightRAGServers(t *testing.T) {
	console := newConsoleServer("127.0.0.1:0", http.NotFoundHandler(), false)
	if console.Addr != "127.0.0.1:0" || console.WriteTimeout.Seconds() != 130 || console.ReadHeaderTimeout.Seconds() != 5 {
		t.Fatalf("console server = %+v", console)
	}
	t.Setenv("FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN", " ")
	if bridge, err := newLightRAGModelBridge(nil, nil); bridge != nil || err != nil {
		t.Fatalf("bridge = %v err = %v, want none without a token", bridge, err)
	}
	t.Setenv("FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN", "bridge-token")
	bridge, err := newLightRAGModelBridge(moduleTestGatewayRegistry(t, nil, nil), nil)
	if err != nil || bridge.Addr != ":8083" || bridge.WriteTimeout.Seconds() != 190 {
		t.Fatalf("bridge = %+v err = %v", bridge, err)
	}
}

func TestServeConsoleReportsListenFailures(t *testing.T) {
	t.Parallel()
	f := testFoundation()
	f.opts.Address = "127.0.0.1:-1"
	err := serveConsole(newConsoleServer(f.opts.Address, http.NotFoundHandler(), false), f)
	requireStartupFailure(t, err, 1, "serve Fusion")

	closed := newConsoleServer("127.0.0.1:0", http.NotFoundHandler(), false)
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	if err = serveConsole(closed, f); err != nil {
		t.Fatalf("closed server: %v, want nil", err)
	}
}

func TestNewProtectedHTTPMigratesIdempotencyAndAuthenticates(t *testing.T) {
	t.Parallel()
	pool := lazyPool(t, pgtest.Isolated(t))
	f := testFoundation()
	f.stores.postgresPool = pool
	f.identity.authenticator = fakeAuthenticator{}
	protected, err := newProtectedHTTP(f)
	if err != nil {
		t.Fatalf("protected HTTP: %v", err)
	}
	handler := protected(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want the authenticator to run first", recorder.Code)
	}
	pool.Close()
	if _, err = newProtectedHTTP(f); err == nil {
		t.Fatal("migration on a closed pool succeeded")
	} else {
		requireStartupFailure(t, err, 2, "configure HTTP idempotency store")
	}
}

func routePattern(mux *http.ServeMux, method, path string) string {
	_, pattern := mux.Handler(httptest.NewRequest(method, path, nil))
	return pattern
}

func TestRouteGroupsRegisterTheirRoutes(t *testing.T) {
	f, s, c := testFoundation(), services{}, testCollabLayer()
	f.identity.authenticator = fakeAuthenticator{}
	f.identity.setupHandler = http.NotFoundHandler()
	protected := func(h http.Handler) http.Handler { return h }

	access := http.NewServeMux()
	registerAccessRoutes(access, f, s, &execution{}, c, protected)
	for _, route := range [][2]string{{"POST", "/auth/login"}, {"GET", "/auth/setup"}, {"GET", "/auth/custom-connectors/callback"}} {
		if routePattern(access, route[0], route[1]) == "" {
			t.Fatalf("access route %s %s is missing", route[0], route[1])
		}
	}
	if routePattern(access, "GET", "/api/v1/agent-cowork/list") != "" || routePattern(access, "GET", "/auth/invitations/x") != "" {
		t.Fatal("optional access routes registered without their services")
	}
	f.identity.service = &identity.Service{}
	access = http.NewServeMux()
	registerAccessRoutes(access, f, s, &execution{developmentEnvironmentService: &developmentenvironment.Service{}}, c, protected)
	for _, route := range [][2]string{{"GET", "/auth/invitations/x"}, {"GET", "/api/v1/workspaces/w/development-environments/e/terminal/x"}} {
		if routePattern(access, route[0], route[1]) == "" {
			t.Fatalf("optional access route %s %s is missing", route[0], route[1])
		}
	}

	catalog := http.NewServeMux()
	registerCatalogRoutes(catalog, f, s, c, protected)
	for _, route := range [][2]string{{"GET", "/api/v1/skill/system-settings-get"}, {"GET", "/api/v1/knowledge-quality"}} {
		if routePattern(catalog, route[0], route[1]) == "" {
			t.Fatalf("catalog route %s %s is missing", route[0], route[1])
		}
	}

	operations := http.NewServeMux()
	registerOperationsRoutes(operations, f, s, &execution{}, c, protected)
	for _, route := range [][2]string{{"GET", "/healthz"}, {"GET", "/readyz"}, {"GET", "/api/v1/task/events"}, {"GET", "/api/v1/tracker-connectors/available"}, {"GET", "/api/v1/platform/tracker-connectors"}} {
		if got := routePattern(operations, route[0], route[1]); got == "" || got == "/" {
			t.Fatalf("operations route %s %s resolves to %q", route[0], route[1], got)
		}
	}
}
