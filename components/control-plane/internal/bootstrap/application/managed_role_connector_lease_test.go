package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type recordingLeaseBroker struct {
	*sandbox.MemorySecretLeaseBroker
	refs []sandbox.SecretLeaseRef
}

func (b *recordingLeaseBroker) Issue(ctx context.Context, audience string, ttl time.Duration, oneTime bool, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
	ref, err := b.MemorySecretLeaseBroker.Issue(ctx, audience, ttl, oneTime, material)
	if err == nil {
		b.refs = append(b.refs, ref)
	}
	return ref, err
}

func TestOwnerConnectorSecretLeaseStaysOutOfProfileAndIsNotShared(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 2, 4, 0, 0, 0, time.UTC)
	broker := &recordingLeaseBroker{MemorySecretLeaseBroker: sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })}
	const token = "owner-token-value"
	resolve := func(_ context.Context, userID, workspaceID, connectionID string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		if userID != "user" || workspaceID != "workspace" {
			return customconnector.SelectedConnection{}, nil, collaboration.ErrForbidden
		}
		return customconnector.SelectedConnection{ID: connectionID, Revision: 7, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"jira": []byte(token), "JIRA_TOKEN": []byte(token)}, nil
	}
	owner := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	other := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace"}}
	lease := ownerConnectorLease{resolve: resolve, broker: broker, connectionRef: "connection-owner"}
	input := managedruntime.StartRequest{InvocationID: "invocation-1", ConnectionRef: "connection-owner", ConnectionRevision: 7, Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", EnvironmentGeneration: 3}}
	environment := cloneEnvironmentFixture{developmentenvironment.Environment{ID: "environment", OwnerID: "user", Ready: true, Generation: 3}}
	result := capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{
		ID: "remote", URL: "https://mcp.example/mcp", ConnectorSlots: []string{"jira"}, CredentialHeaders: map[string]string{"Authorization": "JIRA_TOKEN"},
	}}}}
	value, err := prepareManagedRoleEgress(t.Context(), owner, input, result, environment, &managedProxyFixture{}, "10.2.1.5", "0.0.0.0:8082", lease)
	if err != nil {
		t.Fatal(err)
	}
	if value.MCPSecrets["remote"]["jira"] != nil || string(value.MCPSecrets["remote"]["JIRA_TOKEN"]) != token || string(value.MCPSecrets["remote"]["FUSION_MCP_EGRESS_TOKEN"]) == "" {
		t.Fatalf("runtime injection = %#v", value.MCPSecrets["remote"])
	}
	lock, err := json.Marshal(value.Lock)
	if err != nil || strings.Contains(string(lock), token) {
		t.Fatalf("capability lock stored the secret: %s", lock)
	}
	allowance, err := json.Marshal(collaboration.CapabilityAllowance{ConnectorAuthorized: true, ProfileDigest: "profile-1", SnapshotDigest: "snapshot-1"})
	if err != nil || strings.Contains(string(allowance), token) {
		t.Fatal("allowance stored the secret")
	}
	profile, err := json.Marshal(map[string]string{"connectionRef": "connection-owner", "capabilityDigest": "digest"})
	if err != nil || strings.Contains(string(profile), token) {
		t.Fatal("profile stored the secret")
	}
	if len(broker.refs) != 1 || strings.Contains(broker.refs[0].LeaseID, token) || strings.Contains(broker.refs[0].Audience, token) {
		t.Fatalf("lease ref = %+v", broker.refs)
	}
	if _, err = broker.Exchange(t.Context(), broker.refs[0], broker.refs[0].Audience); !errors.Is(err, sandbox.ErrSecretLeaseConsumed) {
		t.Fatalf("one-time lease was reusable: %v", err)
	}
	if _, err = broker.Exchange(t.Context(), broker.refs[0], "managed-role:invocation-1:remote:other"); err == nil {
		t.Fatal("another user exchanged the owner lease")
	}
	if _, _, err = leaseOwnerConnectorMaterial(t.Context(), other, "workspace", "invocation-1", "remote", []string{"jira"}, nil, &lease); !errors.Is(err, collaboration.ErrForbidden) || len(broker.refs) != 1 {
		t.Fatalf("foreign connection was leased: %v refs=%d", err, len(broker.refs))
	}
	if _, err = prepareManagedRoleEgress(t.Context(), owner, input, result, environment, &managedProxyFixture{}, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{}); !errors.Is(err, ErrManagedRoleMCPAuthenticationUnsupported) {
		t.Fatalf("missing lease broker was treated as success: %v", err)
	}
}

type loseExchangeBroker struct {
	*sandbox.MemorySecretLeaseBroker
	lost int
}

func (b *loseExchangeBroker) Exchange(ctx context.Context, ref sandbox.SecretLeaseRef, audience string) (sandbox.SecretMaterial, error) {
	if b.lost > 0 && strings.Contains(audience, "invoke-carol") {
		b.lost--
		return nil, errors.New("response lost")
	}
	return b.MemorySecretLeaseBroker.Exchange(ctx, ref, audience)
}

type principalEnvironment struct{}

func (principalEnvironment) Get(_ context.Context, principal identity.Principal) (developmentenvironment.Environment, error) {
	return developmentenvironment.Environment{ID: "env-" + principal.SubjectID, OwnerID: principal.SubjectID, Ready: true, Generation: 3}, nil
}

type ownerEgressProxy struct{}

func (ownerEgressProxy) IssueManagedRoleEgress(_ context.Context, owner, environment string, generation uint64, remote *url.URL) (remotetask.CloneEgressLease, error) {
	if generation != 3 || environment != "env-"+owner || remote == nil || remote.Scheme != "https" {
		return remotetask.CloneEgressLease{}, errors.New("wrong binding")
	}
	return remotetask.CloneEgressLease{Username: "lease-" + owner, Token: "egress-" + owner}, nil
}

type ownerCapabilityCatalog struct {
	skills map[string]sandbox.SkillBundleLock
	token  string
}

func (catalog ownerCapabilityCatalog) Prepare(_ context.Context, _ identity.Principal, request capabilityprovisioner.Request) (capabilityprovisioner.Result, error) {
	if request.FrozenFlow == nil || len(request.FrozenFlow.WorkNodes) != 1 {
		return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
	}
	node := request.FrozenFlow.WorkNodes[0]
	lock := sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}
	for _, skill := range node.Skills {
		name, version, ok := strings.Cut(skill, "@")
		if !ok || name == "" || version == "" {
			return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
		}
		if bundle, ok := catalog.skills[name]; ok {
			lock.Skills = append(lock.Skills, bundle)
		} else {
			lock.Skills = append(lock.Skills, sandbox.SkillBundleLock{ID: skill, SkillName: name, Version: version, Digest: "sha256:" + strings.Repeat("d", 64)})
		}

	}
	for _, item := range node.MCP {
		name, version, ok := strings.Cut(item, "@")
		if !ok || name == "" || version == "" {
			return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
		}
		remote := sandbox.RemoteMCPLock{ID: name, ServerName: name, Version: version, URL: "https://" + name + ".example/mcp", Transport: "streamable-http", ProxyPort: 18080, EndpointPath: "/mcp", HealthPath: "/healthz"}
		switch name {
		case "review":
			remote.ConnectorSlots = []string{"jira"}
			remote.CredentialHeaders = map[string]string{"Authorization": "JIRA_TOKEN"}
		case "build":
			remote.ConnectorSlots = []string{"build"}
			remote.CredentialHeaders = map[string]string{"X-Build-Token": "BUILD_TOKEN"}
		default:
			return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
		}
		lock.RemoteMCP = append(lock.RemoteMCP, remote)
	}
	profile := sandbox.StageCapabilityProfile{WorkNodeID: managedRoleWorkNodeID}
	for _, skill := range lock.Skills {
		profile.Skills = append(profile.Skills, skill.ID)
	}
	for _, mcp := range lock.RemoteMCP {
		profile.MCP = append(profile.MCP, mcp.ID)
	}
	if len(profile.Skills) > 0 || len(profile.MCP) > 0 {
		lock.StageProfiles = []sandbox.StageCapabilityProfile{profile}
	}
	return capabilityprovisioner.Result{Lock: lock, DownloadToken: catalog.token}, nil
}

func TestTwoOwnersMaterializeDifferentSkillsMCPAndConnections(t *testing.T) {
	t.Parallel()
	const carolToken = "carol-token-value"
	const erinToken = "erin-token-value"
	goRef := collaborationrunRef("skill", "go", "a")
	javaRef := collaborationrunRef("skill", "java", "b")
	reviewRef := collaborationrunRef("mcp", "review", "c")
	buildRef := collaborationrunRef("mcp", "build", "e")
	repo := &profileRepo{byOwner: map[string]collaborationrun.RoleUseProfile{
		"alice": profileWith(goRef, ""),
		"bob":   profileWith(javaRef, ""),
		"carol": profileWith(reviewRef, "conn-carol"),
		"erin":  profileWith(buildRef, "conn-erin"),
	}}
	execution := roleAutoExecution{repo: repo, roles: &profileCapabilityAuthority{capturingRoles: &capturingRoles{}, repo: repo}, connectors: &capabilityConnectors{allow: func(_ context.Context, principal identity.Principal, _, connection string) (bool, error) {
		switch principal.SubjectID {
		case "carol":
			return connection == "conn-carol", nil
		case "erin":
			return connection == "conn-erin", nil
		default:
			return false, nil
		}
	}}}
	aliceAllowance := frozenAllowance(t, execution, "alice")
	bobAllowance := frozenAllowance(t, execution, "bob")
	carolAllowance := frozenAllowance(t, execution, "carol")
	erinAllowance := frozenAllowance(t, execution, "erin")
	if aliceAllowance.Refs[0].Name != "go" || bobAllowance.Refs[0].Name != "java" || aliceAllowance.ConnectorAuthorized || bobAllowance.ConnectorAuthorized || aliceAllowance.ConnectionRef != "" || bobAllowance.ConnectionRef != "" {
		t.Fatalf("skill allowances = %+v %+v", aliceAllowance, bobAllowance)
	}
	if !carolAllowance.ConnectorAuthorized || carolAllowance.ConnectionRef != "conn-carol" || carolAllowance.Refs[0].Name != "review" || !erinAllowance.ConnectorAuthorized || erinAllowance.ConnectionRef != "conn-erin" || erinAllowance.Refs[0].Name != "build" {
		t.Fatalf("connector allowances = %+v %+v", carolAllowance, erinAllowance)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	now := time.Date(2026, 10, 2, 5, 0, 0, 0, time.UTC)
	broker := &loseExchangeBroker{MemorySecretLeaseBroker: sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now }), lost: 1}
	lease := ownerConnectorLease{resolve: func(_ context.Context, userID, workspaceID, connectionID string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		if workspaceID != "ws-1" {
			return customconnector.SelectedConnection{}, nil, collaboration.ErrForbidden
		}
		switch userID {
		case "carol":
			return customconnector.SelectedConnection{ID: connectionID, Revision: 7, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"JIRA_TOKEN": []byte(carolToken)}, nil
		case "erin":
			return customconnector.SelectedConnection{ID: connectionID, Revision: 7, EnvironmentName: "BUILD_TOKEN"}, sandbox.SecretMaterial{"BUILD_TOKEN": []byte(erinToken)}, nil
		default:
			return customconnector.SelectedConnection{}, nil, collaboration.ErrForbidden
		}
	}, broker: broker}
	aliceWire := materializeOwnerCapability(t, "alice", aliceAllowance, lease)
	bobWire := materializeOwnerCapability(t, "bob", bobAllowance, lease)
	if _, err := materializeOwnerCapabilityResult(t, "carol", carolAllowance, lease); err == nil {
		t.Fatal("lost connector response was prepared")
	}
	carolWire := materializeOwnerCapability(t, "carol", carolAllowance, lease)
	erinWire := materializeOwnerCapability(t, "erin", erinAllowance, lease)
	if len(aliceWire.MCPSecrets) != 0 || len(bobWire.MCPSecrets) != 0 || len(aliceWire.Capabilities.Skills) != 1 || aliceWire.Capabilities.Skills[0].SkillName != "go" || bobWire.Capabilities.Skills[0].SkillName != "java" {
		t.Fatal("skill execution received another owner's connector")
	}
	if carolWire.MCPSecrets["review"]["JIRA_TOKEN"] != carolToken || carolWire.MCPSecrets["review"]["FUSION_MCP_EGRESS_TOKEN"] == "" || carolWire.MCPSecrets["review"]["BUILD_TOKEN"] != "" {
		t.Fatal("carol runner execution did not receive only her connector")
	}
	if erinWire.MCPSecrets["build"]["BUILD_TOKEN"] != erinToken || erinWire.MCPSecrets["build"]["JIRA_TOKEN"] != "" || carolWire.Capabilities.RemoteMCP[0].ID != "review" || erinWire.Capabilities.RemoteMCP[0].ID != "build" {
		t.Fatal("erin runner execution shared carol's connector")
	}
	if len(carolWire.Capabilities.ConnectorBindings) != 1 || carolWire.Capabilities.ConnectorBindings[0].Slot != "jira" || carolWire.Capabilities.ConnectorBindings[0].ConnectorID != "conn-carol" || carolWire.Capabilities.ConnectorBindings[0].Revision != 7 {
		t.Fatalf("frozen connector slot = %+v", carolWire.Capabilities.ConnectorBindings)
	}
	recorded, err := json.Marshal(struct {
		Alice, Bob, Carol, Erin collaboration.CapabilityAllowance
		Locks                   []sandbox.CapabilityLock
	}{*aliceAllowance, *bobAllowance, *carolAllowance, *erinAllowance, []sandbox.CapabilityLock{aliceWire.Capabilities, bobWire.Capabilities, carolWire.Capabilities, erinWire.Capabilities}})
	if err != nil || strings.Contains(string(recorded), carolToken) || strings.Contains(string(recorded), erinToken) || strings.Contains(logs.String(), carolToken) || strings.Contains(logs.String(), erinToken) {
		t.Fatal("connector credential was written into the profile, capability lock, or log")
	}
}

func collaborationrunRef(kind, name, fill string) collaborationrun.CapabilityRef {
	return collaborationrun.CapabilityRef{Kind: kind, Name: name, Version: "1.0.0", Digest: "sha256:" + strings.Repeat(fill, 64)}
}

func frozenAllowance(t *testing.T, execution roleAutoExecution, owner string) *collaboration.CapabilityAllowance {
	t.Helper()
	_, _, allowance, err := execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: owner, WorkspaceIDs: []string{"ws-1"}}, dispatchFor(owner))
	if err != nil || allowance == nil {
		t.Fatalf("%s allowance = %+v %v", owner, allowance, err)
	}
	return allowance
}

func materializeOwnerCapability(t *testing.T, owner string, allowance *collaboration.CapabilityAllowance, lease ownerConnectorLease, workspaces ...string) managedrole.StartRequest {
	t.Helper()
	wire, err := materializeOwnerCapabilityResult(t, owner, allowance, lease, workspaces...)
	if err != nil {
		t.Fatalf("%s prepare = %v", owner, err)
	}
	return wire
}

func materializeOwnerCapabilityResult(t *testing.T, owner string, allowance *collaboration.CapabilityAllowance, lease ownerConnectorLease, workspaces ...string) (managedrole.StartRequest, error) {
	t.Helper()
	workspaceID := "ws-1"
	if len(workspaces) > 0 {
		workspaceID = workspaces[0]
	}
	return materializeOwnerCapabilityFrom(t, owner, allowance, lease, workspaceID, ownerCapabilityCatalog{})
}
func materializeOwnerCapabilityFrom(t *testing.T, owner string, allowance *collaboration.CapabilityAllowance, lease ownerConnectorLease, workspaceID string, catalog managedRoleCapabilityProvisioner) (managedrole.StartRequest, error) {
	t.Helper()
	preparer := managedRoleRuntimePreparer{models: &managedRoleModelFixture{}, actionMode: func(context.Context, identity.Principal, string, string) (string, error) {
		return "smart_approval", nil
	}, capabilities: func(ctx context.Context, principal identity.Principal, input managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		result, err := prepareManagedRoleCapabilities(ctx, principal, catalog, input)
		if err != nil {
			return capabilityprovisioner.Result{}, err
		}
		return prepareManagedRoleEgress(ctx, principal, input, result, principalEnvironment{}, ownerEgressProxy{}, "10.2.1.5", "0.0.0.0:8082", lease)
	}}
	input := managedruntime.StartRequest{
		ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}, InvocationID: "invoke-" + owner, UserID: owner, SessionID: "session-" + owner, TurnID: "turn-" + owner,
		Workspace:     managedruntime.WorkspaceBinding{WorkspaceID: workspaceID, ConversationID: "conv-" + owner, EnvironmentGeneration: 3},
		Definition:    managedruntime.Definition{AgentID: "agent-dev", ReleaseID: "release-1", ReleaseDigest: "digest-server", RolePrompt: "Review the change", Capabilities: allowance.Refs},
		ProfileDigest: allowance.ProfileDigest, CapabilitySnapshotDigest: allowance.SnapshotDigest, ConnectionRef: allowance.ConnectionRef, ConnectionRevision: allowance.ConnectionRevision, Instruction: "continue",
	}
	return preparer.Prepare(t.Context(), identity.Principal{SubjectID: owner, WorkspaceIDs: []string{workspaceID}}, input)
}
