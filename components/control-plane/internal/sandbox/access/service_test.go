package sandboxaccess_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type fakeRuntime struct {
	instance remotetask.AgentRuntimeInstance
	route    remotetask.SandboxRoute
}

func (f fakeRuntime) GetRuntimeInstance(context.Context, string, string) (remotetask.AgentRuntimeInstance, error) {
	return f.instance, nil
}

func (f fakeRuntime) ResolveSandboxRoute(context.Context, string, string, uint64) (remotetask.SandboxRoute, error) {
	return f.route, nil
}

func (f fakeRuntime) ResolveRunnerControlRoute(context.Context, string) (remotetask.SandboxRoute, error) {
	return f.route, nil
}

func TestIssueAndResolveKeepPodAddressAndCredentialServerSide(t *testing.T) {
	now := time.Now().UTC()
	sealer, err := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: fakeRuntime{instance: remotetask.AgentRuntimeInstance{Ready: true, RuntimeGeneration: 7}, route: remotetask.SandboxRoute{Upstream: "http://10.244.2.37:8082/", UpstreamBearer: "gateway-secret", UpstreamRouteID: "provider-route", RuntimeGeneration: 7}}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}
	launch, err := service.IssueLaunch(context.Background(), principal, "workspace-1", "task-1", sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, "", "")
	if err != nil || strings.Contains(launch.URL, "10.244.2.37") || strings.Contains(launch.URL, "gateway-secret") || !strings.Contains(launch.URL, "https://sandbox.example/_auth#token=") || !strings.Contains(launch.URL, "app=agent") {
		t.Fatalf("unexpected issue launch %#v err=%v", launch, err)
	}

	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: "grant-1", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 7, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(5 * time.Minute).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT}}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer resolver-secret"))
	resolved, err := service.ResolveRoute(ctx, &sandboxaccessv1.ResolveRouteRequest{Grant: grant, App: sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT})
	if err != nil || resolved.GetUpstreamBearer() != "gateway-secret" || resolved.GetUpstream() != "http://10.244.2.37:8082/" {
		t.Fatalf("resolved=%#v err=%v", resolved, err)
	}
	runnerRoute, err := service.ResolveRunnerRoute(ctx, &sandboxaccessv1.ResolveRunnerRouteRequest{RouteId: "sandbox-1"})
	if err != nil || runnerRoute.GetUpstreamBearer() != "gateway-secret" || runnerRoute.GetUpstreamRouteId() != "provider-route" || runnerRoute.GetRuntimeGeneration() != 7 {
		t.Fatalf("runner route=%#v err=%v", runnerRoute, err)
	}
}

func TestResolveRouteRechecksCurrentWorkspaceAuthorization(t *testing.T) {
	now := time.Now().UTC()
	sealer, err := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	authorizer := sandboxaccess.WorkspaceAccessFunc(func(_ context.Context, subjectID string) (identity.Principal, error) {
		if subjectID != "user-1" {
			return identity.Principal{}, errors.New("unknown subject")
		}
		return identity.Principal{SubjectID: subjectID}, nil
	})
	service, err := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: fakeRuntime{route: remotetask.SandboxRoute{Upstream: "http://10.244.2.37:8082/", UpstreamBearer: "gateway-secret", RuntimeGeneration: 7}}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret", Authorizer: authorizer, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: "grant-1", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 7, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(5 * time.Minute).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT}}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer resolver-secret"))
	if _, err := service.ResolveRoute(ctx, &sandboxaccessv1.ResolveRouteRequest{Grant: grant, App: sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("revoked membership ResolveRoute() = %v", err)
	}
}

func TestIssueRejectsWorkspaceWithoutMembership(t *testing.T) {
	sealer, _ := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	service, _ := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: fakeRuntime{}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret"})
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-2"}}
	if _, err := service.IssueLaunch(context.Background(), principal, "workspace-1", "task-1", sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, "", ""); !errors.Is(err, sandboxaccess.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestIssueBindsAgentLaunchToRuntimeAttempt(t *testing.T) {
	sealer, _ := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	service, _ := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: fakeRuntime{instance: remotetask.AgentRuntimeInstance{Ready: true, RuntimeGeneration: 7}}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret"})
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}
	launch, err := service.IssueLaunch(context.Background(), principal, "workspace-1", "task-1", sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, "frontend", "2")
	if err != nil || !strings.Contains(launch.URL, "target=g%2F7%2Fworknodes%2Ffrontend%2Fattempts%2F2%2F") {
		t.Fatalf("targeted issue launch = %#v err=%v", launch, err)
	}
}

func TestIssueRequiresAttemptForSessionTerminal(t *testing.T) {
	sealer, _ := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	service, _ := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: fakeRuntime{instance: remotetask.AgentRuntimeInstance{Ready: true, RuntimeGeneration: 7}}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret"})
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}
	for _, test := range []struct {
		name       string
		app        string
		workNodeID string
		attempt    string
		wantErr    error
	}{
		{name: "targeted session terminal", app: "session-terminal", workNodeID: "frontend", attempt: "2"},
		{name: "missing session target", app: "session-terminal", wantErr: sandboxaccess.ErrInvalidTarget},
		{name: "task terminal target", app: "terminal", workNodeID: "frontend", attempt: "2", wantErr: sandboxaccess.ErrInvalidTarget},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, ok := sandboxaccess.ParseApp(test.app)
			if !ok {
				t.Fatalf("ParseApp(%q) failed", test.app)
			}
			launch, err := service.IssueLaunch(context.Background(), principal, "workspace-1", "task-1", app, test.workNodeID, test.attempt)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("err = %v, want %v", err, test.wantErr)
			}
			if test.wantErr == nil && (!strings.Contains(launch.URL, "app=session-terminal") || !strings.Contains(launch.URL, "target=g%2F7%2Fworknodes%2Ffrontend%2Fattempts%2F2%2F")) {
				t.Fatalf("targeted launch = %#v", launch)
			}
		})
	}
}
