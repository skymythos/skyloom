package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type reportRootFixture struct{ groupIMRootFixture }

func (r *reportRootFixture) Get(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error) {
	return employee.View{}, nil
}
func (r *reportRootFixture) PrepareExecution(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error) {
	return employee.View{}, nil
}

func TestReportSourceRechecksCurrentPlatformInstallationHumanAndAllowlist(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	channel := larkChannelBootstrap{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app", ConnectionID: "org:lark", Issuer: "https://open.larksuite.com"}
	config := &fakeMessageChannelService{config: enterpriseconnector.MessageChannelConfig{ProviderConfig: enterpriseconnector.ProviderConfig{ID: "lark", OrganizationID: "org", ExternalTenantID: "tenant", AppID: "app", Region: enterpriseconnector.ProviderRegionLark, MessageEnabled: true}}}
	a := &roleAutoRuntime{employees: &reportRootFixture{}}
	base := newGroupChatIM(nil, groupIMIdentityFixture{p}, groupIMAllowlist(true))
	j := groups.Invocation{OwnerID: "owner", WorkspaceID: "ws", EmployeeID: "employee", Source: groups.InvocationSource{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app", ConnectionID: "org:lark", Issuer: channel.Issuer, InstallationID: groupChatInstallation(channel), SenderID: "trusted-sender", ExternalGroupID: "chat"}}
	gate := reportSourceAuthority(config, a, base)
	if current, err := gate(t.Context(), j); err != nil || current.SubjectID != "owner" {
		t.Fatalf("valid source rejected: %+v %v", current, err)
	}
	config.config.MessageEnabled = false
	if _, err := gate(t.Context(), j); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
	config.config.MessageEnabled = true
	config.config.AppID = "another-installation"
	if _, err := gate(t.Context(), j); err == nil {
		t.Fatal("changed installation inherited report")
	}
	config.config.AppID = "app"
	base.allowlist = groupIMAllowlist(false)
	if _, err := gate(t.Context(), j); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
	base.allowlist = groupIMAllowlist(true)
	a.employees = nil
	if _, err := gate(t.Context(), j); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestReportRoleSourceRejectsRetiredRoleBot(t *testing.T) {
	t.Parallel()
	j := groups.Invocation{Source: groups.InvocationSource{ManagedAgentID: "role-bot"}}
	base := newGroupChatIM(nil, nil, groupIMAllowlist(true))
	a := &roleAutoRuntime{}
	gate := reportSourceAuthority(&fakeMessageChannelService{}, a, base)
	if _, err := gate(t.Context(), j); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
}
