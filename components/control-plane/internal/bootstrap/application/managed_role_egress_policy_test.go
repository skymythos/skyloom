package application

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestManagedRoleEgressFollowsMCPEndpointPolicy(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	input := managedruntime.StartRequest{Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", EnvironmentGeneration: 3}}
	environment := cloneEnvironmentFixture{developmentenvironment.Environment{ID: "environment", OwnerID: "user", Ready: true, Generation: 3}}
	result := capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{ID: "plain", URL: "http://mcp.internal.svc:8080"}}}}
	for name, tc := range map[string]struct {
		policy mcpendpoint.Policy
		ok     bool
	}{
		"http allowed by default": {mcpendpoint.Policy{AllowPlaintext: true}, true},
		"http rejected when off":  {mcpendpoint.Policy{}, false},
	} {
		proxy := &managedProxyFixture{}
		_, err := prepareManagedRoleEgress(t.Context(), principal, input, result, environment, proxy, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{mcpPolicy: tc.policy})
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, managedruntime.ErrInvalid) {
			t.Fatalf("%s: err=%v", name, err)
		}
		if tc.ok && (len(proxy.authorities) != 1 || proxy.authorities[0] != "http://mcp.internal.svc:8080") {
			t.Fatalf("%s: authorities=%v", name, proxy.authorities)
		}
	}
}

func TestManagedRoleEgressWithoutPolicyRejectsHTTP(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	input := managedruntime.StartRequest{Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", EnvironmentGeneration: 3}}
	environment := cloneEnvironmentFixture{developmentenvironment.Environment{ID: "environment", OwnerID: "user", Ready: true, Generation: 3}}
	result := capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{ID: "plain", URL: "http://mcp.internal.svc:8080"}}}}
	if _, err := prepareManagedRoleEgress(t.Context(), principal, input, result, environment, &managedProxyFixture{}, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{}); !errors.Is(err, managedruntime.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
}
