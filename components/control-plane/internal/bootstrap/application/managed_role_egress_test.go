package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type managedProxyFixture struct {
	environments, authorities []string
	releases                  int
	failAt                    int
}

func (f *managedProxyFixture) IssueManagedRoleEgress(_ context.Context, owner, environment string, generation uint64, remote *url.URL) (remotask remotetask.CloneEgressLease, err error) {
	if owner != "user" || generation != 3 {
		return remotetask.CloneEgressLease{}, errors.New("wrong binding")
	}
	f.environments = append(f.environments, environment)
	f.authorities = append(f.authorities, remote.String())
	if len(f.authorities) == f.failAt {
		return remotetask.CloneEgressLease{}, errors.New("unavailable")
	}
	return remotetask.CloneEgressLease{Username: fmt.Sprintf("lease-%d", len(f.authorities)), Token: "private-token", Release: func(context.Context) error { f.releases++; return nil }}, nil
}

func TestManagedRoleEgressScopesEachMCPToActualEnvironment(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	input := managedruntime.StartRequest{Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", Path: "/workspace/sessions/workspace/conversation", EnvironmentGeneration: 3}}
	environment := cloneEnvironmentFixture{developmentenvironment.Environment{ID: "environment", OwnerID: "user", Ready: true, Generation: 3}}
	result := func() capabilityprovisioner.Result {
		return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{ID: "one", URL: "https://one.example/mcp?version=1"}, {ID: "two", URL: "https://two.example/mcp"}}}}
	}
	proxy := &managedProxyFixture{}
	value, err := prepareManagedRoleEgress(t.Context(), principal, input, result(), environment, proxy, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{})
	if err != nil {
		t.Fatal(err)
	}
	if len(proxy.authorities) != 2 || proxy.authorities[0] != "https://one.example" || proxy.environments[0] != "environment" || value.Lock.RemoteMCP[0].EgressProxyURL != "http://10.2.1.5:8082" || value.Lock.RemoteMCP[0].EgressProxyTaskID == value.Lock.RemoteMCP[1].EgressProxyTaskID || string(value.MCPSecrets["two"]["FUSION_MCP_EGRESS_TOKEN"]) != "private-token" {
		t.Fatal("MCP lease binding mismatch")
	}
	proxy = &managedProxyFixture{failAt: 2}
	if _, err = prepareManagedRoleEgress(t.Context(), principal, input, result(), environment, proxy, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{}); err == nil || proxy.releases != 1 {
		t.Fatalf("failure did not release first lease: %v", err)
	}
	environment.value.Generation = 4
	proxy = &managedProxyFixture{}
	if _, err = prepareManagedRoleEgress(t.Context(), principal, input, result(), environment, proxy, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{}); err == nil || len(proxy.authorities) != 0 {
		t.Fatal("stale environment received leases")
	}
}

type cloneEnvironmentFixture struct {
	value developmentenvironment.Environment
}

func (f cloneEnvironmentFixture) Get(context.Context, identity.Principal) (developmentenvironment.Environment, error) {
	return f.value, nil
}
