package application

import (
	"context"
	"errors"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
	"strings"
	"testing"
)

func TestCurrentEmployeeTrainingUpdatesConfigurationWithoutPublishingRole(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	value, err := f.directory.HireFormed(t.Context(), f.principal, "hire-training", f.request, "formation-training", "release-training")
	if err != nil {
		t.Fatal(err)
	}
	publisher := &employeeFormationPublisher{employees: f.directory}
	formation := employeelearning.Formation{ID: "current-training", Request: employeelearning.FormRequest{Training: true, EmployeeID: value.EmployeeID, WorkspaceID: "ws", Name: "Reviewer", Intent: "Verify before delivery"}, TrainingTarget: &employeelearning.TrainingTarget{EmployeeRevision: value.Revision, Configuration: *value.Configuration}}
	skill := employeelearning.Artifact{Kind: "skill", Name: "verify", Version: "1.0.0", Digest: "sha256:verified"}
	artifact, err := publisher.TrainingRole(t.Context(), f.principal, formation, []employee.Experience{{Title: "Check", Content: "Run tests"}}, []employeelearning.Artifact{skill})
	if err != nil || artifact.Kind != "employee" || artifact.ID != value.EmployeeID || artifact.ReleaseID != "" || artifact.Configuration == nil || !strings.Contains(artifact.Configuration.Instructions, "Run tests") {
		t.Fatalf("training artifact: %+v %v", artifact, err)
	}
	if len(artifact.Configuration.Capabilities) != 1 || artifact.Configuration.Capabilities[0].Name != "verify" {
		t.Fatal("trained skill missing")
	}
	id, err := publisher.ApplyTraining(t.Context(), f.principal, formation, artifact)
	if err != nil || id != value.EmployeeID {
		t.Fatalf("apply: %s %v", id, err)
	}
	updated, err := f.directory.Get(t.Context(), f.principal, id, f.request.ExecutionScope)
	if err != nil || updated.Revision != value.Revision+1 || !strings.Contains(updated.Configuration.Instructions, "Run tests") {
		t.Fatalf("configuration not updated: %+v %v", updated, err)
	}
	if replay, err := publisher.ApplyTraining(t.Context(), f.principal, formation, artifact); err != nil || replay != id {
		t.Fatalf("training replay: %s %v", replay, err)
	}
	if _, err := publisher.TrainingRole(t.Context(), f.principal, employeelearning.Formation{}, nil, nil); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("missing training baseline: %v", err)
	}
	if _, err := publisher.ApplyTraining(t.Context(), f.principal, formation, employeelearning.Artifact{Kind: "role", ID: id}); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("old role artifact accepted: %v", err)
	}
}

func TestCurrentEmployeeResolverAndAssignmentUseStableIdentity(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	value, err := f.directory.Hire(t.Context(), f.principal, "hire-assignment", f.request)
	if err != nil {
		t.Fatal(err)
	}
	resolve := employeeRuntimeResolver(f.directory)
	lock, err := resolve(t.Context(), f.principal, "ws", value.EmployeeID)
	if err != nil || lock.IdentitySource != "employee" || lock.ManagedRole.Instructions != value.Configuration.Instructions {
		t.Fatalf("runtime config: %+v %v", lock, err)
	}
	if _, err := resolve(t.Context(), f.principal, "ws", "missing"); !errors.Is(err, collaboration.ErrNotFound) {
		t.Fatalf("missing employee: %v", err)
	}
	assignment, err := employeeAssignment(f.directory)(t.Context(), f.principal, value.EmployeeID, "ws", "")
	if err != nil || assignment.Root || !strings.Contains(assignment.Source.Content, `"employeeId":"`+value.EmployeeID+`"`) || strings.Contains(assignment.Source.Content, "releaseId") {
		t.Fatalf("assignment: %+v %v", assignment, err)
	}
	if _, err = f.directory.Retire(t.Context(), f.principal, "retire-assignment", employee.LifecycleRequest{EmployeeID: value.EmployeeID, ExpectedRevision: value.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(t.Context(), f.principal, "ws", value.EmployeeID); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("inactive employee: %v", err)
	}
}

type currentWorkNodeExperience struct {
	items []employee.Experience
	err   error
}

func (f currentWorkNodeExperience) Recall(_ context.Context, _ identity.Principal, q employee.ExperienceQuery, query string) ([]employee.Experience, error) {
	if query != "verify" || q.State != "active" || q.EmployeeID != "employee" || q.WorkspaceID != "ws" {
		return nil, employee.ErrInvalid
	}
	return f.items, f.err
}
func TestCurrentEmployeeWorkNodeFreezesRecalledExperience(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	f.resolver.learning = currentWorkNodeExperience{items: []employee.Experience{{ID: "entry", Revision: 3, Title: "Check before delivery", Content: "Run tests"}}}
	scope := employee.ExecutionScope{WorkspaceID: "ws"}
	value, err := f.resolver.resolve(t.Context(), f.principal, scope, "employee", true, "verify")
	if err != nil || !strings.Contains(value.Spec.Prompt, "Run tests") || !strings.Contains(value.Spec.Prompt, "entry，版本 3") {
		t.Fatalf("experience not frozen: %+v %v", value, err)
	}
	f.resolver.learning = currentWorkNodeExperience{err: employee.ErrUnavailable}
	if _, err = f.resolver.resolve(t.Context(), f.principal, scope, "employee", true, "verify"); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCurrentEmployeeProfileRejectsMissingAuthorityAndRecoversConcurrentPreparation(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	value := employee.Instance{EmployeeID: "employee", OwnerUserID: "owner", Kind: employee.Professional, Lifecycle: employee.Active, Configuration: &employee.Configuration{Instructions: "Review"}}
	scope := employee.ExecutionScope{WorkspaceID: "ws"}
	for _, test := range []struct {
		owner string
		kind  employee.Kind
		want  error
	}{{"foreign", employee.Professional, employee.ErrForbidden}, {"owner", employee.Root, employee.ErrNotReady}, {"owner", employee.Professional, employee.ErrUnavailable}} {
		value.OwnerUserID, value.Kind = test.owner, test.kind
		if _, err := (employeeProfilePreparer{}).PrepareExecution(t.Context(), p, value, scope); !errors.Is(err, test.want) {
			t.Fatalf("profile authority: %v want %v", err, test.want)
		}
	}
	f := newEmployeeProfileFixture(t)
	hired, err := f.directory.Hire(t.Context(), f.principal, "hire-race", f.request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.directory.PrepareExecution(t.Context(), f.principal, hired.EmployeeID, f.request.ExecutionScope); err != nil {
		t.Fatal(err)
	}
	preparer := employeeProfilePreparer{current: func() *roleAutoRuntime { return f.automatic }, readiness: f.readiness}
	query := collaborationrun.ProfileQuery{EmployeeID: hired.EmployeeID, OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws", AgentID: hired.EmployeeID}
	ready, err := preparer.recoverProfile(t.Context(), f.principal, hired.Instance, f.request.ExecutionScope, query, collaborationrun.ErrConflict)
	if err != nil || ready.State != employee.Ready {
		t.Fatalf("concurrent preparation lost winning profile: %+v %v", ready, err)
	}
	denied, err := preparer.recoverProfile(t.Context(), f.principal, hired.Instance, f.request.ExecutionScope, query, collaborationrun.ErrForbidden)
	if err != nil || denied.State != employee.Blocked {
		t.Fatalf("connection denial: %+v %v", denied, err)
	}
	if _, err = preparer.recoverProfile(t.Context(), f.principal, hired.Instance, f.request.ExecutionScope, query, employee.ErrUnavailable); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("dependency failure lost: %v", err)
	}
}

func TestCurrentTemplateResolutionRejectsMissingAndUnusableDefinitions(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner"}
	role := &employeeRolesFixture{lock: collaboration.AgentLock{ManagedRole: &assetlibrary.ManagedRoleSpec{Name: "template", Instructions: "Review", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: "skill", Name: "review", Version: "1", Digest: "digest", AssetID: "skill"}}}}}
	asset := assetlibrary.Asset{ID: "template", Kind: assetlibrary.KindAgent, Status: assetlibrary.StatusActive, LatestVersion: "1", Releases: []assetlibrary.Release{{ID: "release", Version: "1", WorkspaceID: "ws"}}}
	if _, err := (employeeRoleResolver{}).ResolveTemplate(t.Context(), p, "template", employee.ExecutionScope{}); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing template resolver: %v", err)
	}
	resolver := employeeRoleResolver{assets: employeeAssetsFixture{asset: asset}, roles: role}
	descriptor, err := resolver.ResolveTemplate(t.Context(), p, "template", employee.ExecutionScope{})
	if err != nil || descriptor.DisplayName != "template" || descriptor.Configuration.DefaultModel.Model != "model" || descriptor.Configuration.Capabilities[0].AssetID != "skill" {
		t.Fatalf("template copy: %+v %v", descriptor, err)
	}
	role.lock.ManagedRole = nil
	if _, err := resolver.ResolveTemplate(t.Context(), p, "template", employee.ExecutionScope{}); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("missing definition: %v", err)
	}
	asset.Releases = nil
	resolver.assets = employeeAssetsFixture{asset: asset}
	if _, err := resolver.ResolveTemplate(t.Context(), p, "template", employee.ExecutionScope{}); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("missing publication: %v", err)
	}
	asset.Status = assetlibrary.StatusDeleted
	resolver.assets = employeeAssetsFixture{asset: asset}
	if _, err := resolver.ResolveTemplate(t.Context(), p, "template", employee.ExecutionScope{}); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("inactive template: %v", err)
	}
}

func TestCurrentEmployeeDiscoveryIsSharedByWebAndCoordinator(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	value, err := f.directory.Hire(t.Context(), f.principal, "hire-discovery", f.request)
	if err != nil {
		t.Fatal(err)
	}
	market, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	hub, err := collaboration.New(collaboration.Config{Repository: collaborationtest.NewMemoryRepository(), Marketplace: market, Conversations: conversationAuthorizer{}, ManagedCapabilities: allowManagedCapabilities{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = hub.SetEmployeeResolver(employeeRuntimeResolver(f.directory)); err != nil {
		t.Fatal(err)
	}
	f.automatic.roles = hub
	root := collaborationrun.Root{OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws"}
	coordinator, err := f.automatic.searchLedRoles(t.Context(), f.principal, root, []byte(`{}`))
	if err != nil || !strings.Contains(string(coordinator), value.EmployeeID) {
		t.Fatalf("coordinator employee discovery: %s %v", coordinator, err)
	}
	web, err := (webLedBridge{auto: f.automatic}).SearchLed(t.Context(), f.principal, "ws", "conv", "")
	if err != nil || !strings.Contains(string(web), value.EmployeeID) {
		t.Fatalf("web employee discovery: %s %v", web, err)
	}
	if _, err := (hubManagedRoles{roles: hub}).IsFusionManagedRole(t.Context(), f.principal, "ws", value.EmployeeID, value.ExecutionReference().ReleaseID); err != nil {
		t.Fatalf("employee metadata rejected: %v", err)
	}
}
