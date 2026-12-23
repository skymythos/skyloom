package application

import (
	"context"
	"encoding/json"
	"errors"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"strings"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type workNodeDirectoryFixture struct {
	view           employee.View
	err            error
	gets, prepares int
	changed        bool
	afterFirst     func(*employee.View) error
	scope          employee.ExecutionScope
}

func (d *workNodeDirectoryFixture) Get(_ context.Context, p identity.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	d.gets++
	d.scope = scope
	if d.err != nil {
		return employee.View{}, d.err
	}
	if p.SubjectID != d.view.OwnerUserID || id != d.view.EmployeeID {
		return employee.View{}, employee.ErrNotFound
	}
	v := d.view
	if d.changed && d.gets > 1 {
		v.Revision++
	}
	if d.gets > 1 && d.afterFirst != nil {
		if err := d.afterFirst(&v); err != nil {
			return employee.View{}, err
		}
	}
	return v, nil
}

func (d *workNodeDirectoryFixture) PrepareExecution(ctx context.Context, p identity.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	d.prepares++
	return d.Get(ctx, p, id, scope)
}

type workNodeProfilesFixture struct {
	profile collaborationrun.RoleUseProfile
	status  string
	err     error
}

func (f *workNodeProfilesFixture) ResolveRoleProfile(context.Context, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
	return collaborationrun.ProfileResolution{Status: f.status, Profile: f.profile}, f.err
}

type workNodeModelsFixture struct {
	lock             workspaceagent.ModelLock
	err              error
	taskErr          error
	executionRuntime string
	executionErr     error
	executionCalls   int
	executionRef     *workspaceagent.ModelRef
	executionOwner   string
}

func (f *workNodeModelsFixture) LockModel(_ context.Context, _ workspaceagent.ModelRef, runtime string) (workspaceagent.ModelLock, error) {
	if runtime == "" && f.taskErr != nil {
		return workspaceagent.ModelLock{}, f.taskErr
	}
	return f.lock, f.err
}

func (f *workNodeModelsFixture) LockModelExecution(ctx context.Context, ref *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error) {
	f.executionCalls++
	if ref != nil {
		copy := *ref
		f.executionRef = &copy
	}
	p, _ := identity.PrincipalFromContext(ctx)
	f.executionOwner = p.SubjectID
	return workspaceagent.ModelExecution{RuntimeID: f.executionRuntime, Model: f.lock}, f.executionErr
}

func (f *workNodeModelsFixture) LockPersonal(context.Context, string) (workspaceagent.ModelLock, error) {
	return f.lock, f.err
}

type workNodeResolverFixture struct {
	resolver  *employeeWorkNodeResolver
	directory *workNodeDirectoryFixture
	profiles  *workNodeProfilesFixture
	roles     *employeeRolesFixture
	models    *workNodeModelsFixture
	principal identity.Principal
}

func newWorkNodeResolverFixture() workNodeResolverFixture {
	configuration := &employee.Configuration{Instructions: "Review the frozen changes", Responsibility: "Review", Capabilities: []employee.CapabilityRef{{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "skill-digest"}, {Kind: "mcp", Name: "lookup", Version: "2.0.0", Digest: "mcp-digest"}}, DefaultModel: &employee.ModelRef{GatewayID: "gateway", Model: "shared"}}
	ref := (employee.Instance{EmployeeID: "employee", Configuration: configuration}).ExecutionReference()
	d := &workNodeDirectoryFixture{view: employee.View{Instance: employee.Instance{EmployeeID: "employee", OwnerUserID: "owner", Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1, DisplayName: "Reviewer", Configuration: configuration}, Readiness: employee.Readiness{State: employee.Ready, ProfileRevision: 1, CapabilityRevision: "cap-digest"}}}
	profiles := &workNodeProfilesFixture{status: "ready", profile: collaborationrun.RoleUseProfile{EmployeeID: "employee", OwnerUserID: "owner", ReleaseID: ref.ReleaseID, Revision: 1, CapabilityDigest: "cap-digest", CapabilityRefs: []collaborationrun.CapabilityRef{{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "skill-digest"}, {Kind: "mcp", Name: "lookup", Version: "2.0.0", Digest: "mcp-digest"}}}}
	roles := &employeeRolesFixture{lock: collaboration.AgentLock{AssetID: ref.AssetID, ReleaseID: ref.ReleaseID, ReleaseVersion: ref.Version, ReleaseDigest: ref.Digest, ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "Review the frozen changes", Description: "Review", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "shared"}}}}
	models := &workNodeModelsFixture{executionRuntime: "codex", lock: workspaceagent.ModelLock{GatewayID: "gateway", LogicalModel: "shared", ProviderID: "provider", ModelID: "physical", Protocol: "openai-responses", GatewayRevision: 1, CredentialRevision: 1, CredentialUserID: "owner"}}
	return workNodeResolverFixture{resolver: &employeeWorkNodeResolver{directory: d, profiles: profiles, roles: roles, models: models}, directory: d, profiles: profiles, roles: roles, models: models, principal: identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}}
}

func TestEmployeeWorkNodeSecondDirectoryReadFailure(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	failure := errors.New("second directory read failed")
	f.directory.afterFirst = func(*employee.View) error { return failure }
	_, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
	if f.directory.gets != 2 || !errors.Is(err, failure) {
		t.Fatalf("second read failure lost: gets=%d, err=%v", f.directory.gets, err)
	}
}

func TestEmployeeWorkNodeSecondDirectoryReadRejectsUnavailableEmployee(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*employee.View)
	}{
		{"retired", func(v *employee.View) { v.Lifecycle = employee.Retired }},
		{"blocked", func(v *employee.View) { v.Readiness.State = employee.Blocked }},
		{"unavailable", func(v *employee.View) { v.Readiness.State = employee.Unavailable }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkNodeResolverFixture()
			f.directory.afterFirst = func(v *employee.View) error {
				tc.mutate(v)
				return nil
			}
			_, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
			if f.directory.gets != 2 || !errors.Is(err, employee.ErrRevisionConflict) {
				t.Fatalf("employee became unusable during resolution: gets=%d, err=%v", f.directory.gets, err)
			}
		})
	}
}

func TestEmployeeWorkNodeFreezePropagatesTaskModelFailure(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	failure := errors.New("Task model resolution failed")
	f.models.taskErr = failure
	request := remotetask.CreateRequest{WorkspaceID: "ws", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "shared"}}
	nodes := []flowspec.WorkNode{{ID: "review", Employee: &flowspec.EmployeeReference{ID: "employee"}}}
	frozen, err := f.resolver.freeze(t.Context(), f.principal, request, nodes)
	if !errors.Is(err, failure) || frozen != nil || f.directory.prepares != 1 || f.directory.gets != 2 {
		t.Fatalf("freeze lost Task model error: frozen=%#v, err=%v, prepares=%d, gets=%d", frozen, err, f.directory.prepares, f.directory.gets)
	}
	if !strings.Contains(err.Error(), "worknode review") {
		t.Fatalf("freeze omitted failing node identity: %v", err)
	}
}

func TestEmployeeWorkNodeDefinitionIsReadOnlyIndependentAndSanitized(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	got, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
	if err != nil {
		t.Fatal(err)
	}
	if f.directory.prepares != 0 || got.Spec.Employee != nil || got.Spec.Prompt != "Review the frozen changes" || got.Spec.AgentRuntime.Name != "codex" || got.Spec.Model != "gateway/shared" {
		t.Fatalf("definition = %#v, prepares=%d", got, f.directory.prepares)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"ownerUserId", "credential", "connectionRef", "experience", "employee\":"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("leaked %s in %s", private, encoded)
		}
	}
	got.Spec.Skills[0] = "modified"
	if f.profiles.profile.CapabilityRefs[0].Name != "review" {
		t.Fatal("copied capability aliases employee profile")
	}
}

func TestEmployeeWorkNodeAdmissionRejectsInvalidAuthorities(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*workNodeResolverFixture)
		want   error
	}{
		{"unwired", func(f *workNodeResolverFixture) { f.resolver.directory = nil }, employee.ErrUnavailable},
		{"foreign owner", func(f *workNodeResolverFixture) { f.principal.SubjectID = "other" }, employee.ErrNotFound},
		{"workspace", func(f *workNodeResolverFixture) { f.principal.WorkspaceIDs = nil }, employee.ErrForbidden},
		{"retired", func(f *workNodeResolverFixture) { f.directory.view.Lifecycle = employee.Retired }, employee.ErrNotReady},
		{"root", func(f *workNodeResolverFixture) { f.directory.view.Kind = employee.Root }, employee.ErrNotReady},
		{"blocked", func(f *workNodeResolverFixture) { f.directory.view.Readiness.State = employee.Blocked }, employee.ErrNotReady},
		{"binding missing", func(f *workNodeResolverFixture) { f.directory.view.Configuration = nil }, employee.ErrNotReady},
		{"role revoked", func(f *workNodeResolverFixture) { f.roles.denied = true }, employee.ErrForbidden},
		{"role unavailable", func(f *workNodeResolverFixture) { f.roles.unavailable = true }, employee.ErrNotReady},
		{"release changed", func(f *workNodeResolverFixture) { f.roles.lock.ReleaseDigest = "other" }, employee.ErrRevisionConflict},
		{"role missing", func(f *workNodeResolverFixture) { f.roles.lock.ManagedRole = nil }, employee.ErrRevisionConflict},
		{"profile unavailable", func(f *workNodeResolverFixture) { f.profiles.err = employee.ErrUnavailable }, employee.ErrUnavailable},
		{"profile owner", func(f *workNodeResolverFixture) { f.profiles.profile.OwnerUserID = "other" }, employee.ErrNotReady},
		{"profile employee", func(f *workNodeResolverFixture) { f.profiles.profile.EmployeeID = "other" }, employee.ErrNotReady},
		{"connection", func(f *workNodeResolverFixture) { f.profiles.profile.ConnectionRef = "secret-connection" }, employee.ErrNotReady},
		{"unknown capability", func(f *workNodeResolverFixture) {
			f.directory.view.Configuration.Capabilities[0].Kind = "cli"
			configurationRef := f.directory.view.ExecutionReference()
			f.roles.lock.ReleaseID, f.roles.lock.ReleaseDigest = configurationRef.ReleaseID, configurationRef.Digest
		}, employee.ErrNotReady},
		{"empty instructions", func(f *workNodeResolverFixture) { f.roles.lock.ManagedRole.Instructions = "" }, employee.ErrNotReady},
		{"personal key", func(f *workNodeResolverFixture) {
			f.models.executionErr = workspaceagent.ErrPersonalCredentialUnavailable
		}, employee.ErrPersonalCredentialRequired},
		{"model denied", func(f *workNodeResolverFixture) { f.models.executionErr = errors.New("model denied") }, employee.ErrNotReady},
		{"changed during read", func(f *workNodeResolverFixture) { f.directory.changed = true }, employee.ErrRevisionConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkNodeResolverFixture()
			tc.mutate(&f)
			if _, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee"); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestEmployeeWorkNodeDefaultModelUsesConfiguredCLI(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	f.roles.lock.ManagedRole.DefaultModel = nil
	f.roles.lock.ManagedRole.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "shared"}
	f.models.executionRuntime = "pi"
	got, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
	if err != nil || got.Spec.AgentRuntime.Name != "pi" || got.Spec.Model != "gateway/shared" {
		t.Fatalf("configured model execution = %#v, %v", got, err)
	}
	if f.models.executionCalls != 1 || f.models.executionRef == nil || *f.models.executionRef != (workspaceagent.ModelRef{GatewayID: "gateway", Model: "shared"}) || f.models.executionOwner != "owner" {
		t.Fatalf("recommended model not locked for owner: %#v", f.models)
	}
}

func TestEmployeeWorkNodeDefaultModelRejectsUnavailableCLI(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{workspaceagent.ErrModelRuntimeUnconfigured, workspaceagent.ErrModelRuntimeUnavailable, workspaceagent.ErrPersonalCredentialUnavailable} {
		t.Run(failure.Error(), func(t *testing.T) {
			f := newWorkNodeResolverFixture()
			f.roles.lock.ManagedRole.DefaultModel = nil
			f.roles.lock.ManagedRole.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "shared"}
			f.models.executionErr = failure
			want := employee.ErrNotReady
			if errors.Is(failure, workspaceagent.ErrPersonalCredentialUnavailable) {
				want = employee.ErrPersonalCredentialRequired
			}
			got, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
			if !errors.Is(err, want) || got.Spec.AgentRuntime.Name != "" || f.models.executionCalls != 1 {
				t.Fatalf("unavailable configured CLI selected fallback: %#v, %v", got, err)
			}
		})
	}
}

func TestEmployeeWorkNodeUsesPublishedRecommendationsAndDefaults(t *testing.T) {
	t.Parallel()
	for _, withDefault := range []bool{false, true} {
		f := newWorkNodeResolverFixture()
		f.roles.lock.ManagedRole.DefaultModel = nil
		if withDefault {
			f.roles.lock.ManagedRole.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "shared"}
		}
		got, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
		if err != nil || got.Spec.AgentRuntime.Name == "" {
			t.Fatalf("default definition = %#v, %v", got, err)
		}
	}
	f := newWorkNodeResolverFixture()
	f.roles.lock.ManagedRole.DefaultModel = nil
	f.models.lock.Protocol = "invalid"
	if _, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee"); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("unknown protocol = %v", err)
	}
}

func TestEmployeeWorkNodeFreezeResolvesBeforeSnapshotAndPreservesTopology(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	f.directory.view.Configuration.MCPToolPolicies = map[string]map[string]string{"mcp/lookup@2.0.0": {"write": "deny"}}
	ref := f.directory.view.ExecutionReference()
	f.roles.lock.ReleaseID, f.roles.lock.ReleaseDigest = ref.ReleaseID, ref.Digest
	nodes := []flowspec.WorkNode{{ID: "review", Title: "Custom node title", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, DependsOn: []string{"build"}, Inputs: []string{"patch"}, Outputs: []string{"report"}}}
	request := remotetask.CreateRequest{WorkspaceID: "ws", ProjectID: "project", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "shared"}}
	frozen, err := f.resolver.freeze(t.Context(), f.principal, request, nodes)
	if err != nil {
		t.Fatal(err)
	}
	got := frozen[0]
	if f.directory.prepares != 1 || f.directory.scope.ProjectID != "project" || got.Employee != nil || got.Prompt != "Review the frozen changes" || got.Title != nodes[0].Title || got.DependsOn[0] != "build" || got.Outputs[0] != "report" {
		t.Fatalf("freeze = %#v, prepares=%d", got, f.directory.prepares)
	}
	f.roles.lock.ManagedRole.Instructions = "new version"
	f.directory.view.Configuration.MCPToolPolicies["mcp/lookup@2.0.0"]["write"] = "allow"
	if got.EmployeeMCPToolPolicies["mcp/lookup@2.0.0"]["write"] != "deny" {
		t.Fatalf("frozen employee tool policies = %#v", got.EmployeeMCPToolPolicies)
	}
	if got.Prompt != "Review the frozen changes" || nodes[0].Employee == nil || nodes[0].Prompt != "" {
		t.Fatal("freeze changed after employee upgrade or mutated source")
	}
	plain := []flowspec.WorkNode{{Prompt: "embedded"}}
	if result, err := (*employeeWorkNodeResolver)(nil).freeze(t.Context(), f.principal, request, plain); err != nil || result[0].Prompt != "embedded" {
		t.Fatalf("embedded freeze = %#v, %v", result, err)
	}
}

func TestEmployeeWorkNodeFreezeRejectsOverridesAndUnresolvedEmployees(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	node := flowspec.WorkNode{ID: "review", Employee: &flowspec.EmployeeReference{ID: "employee"}, Model: "override"}
	request := remotetask.CreateRequest{WorkspaceID: "ws"}
	if _, err := f.resolver.freeze(t.Context(), f.principal, request, []flowspec.WorkNode{node}); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("override accepted: %v", err)
	}
	node.Model = ""
	f.directory.view.Lifecycle = employee.Retired
	if _, err := f.resolver.freeze(t.Context(), f.principal, request, []flowspec.WorkNode{node}); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("retired employee accepted: %v", err)
	}
}

func TestTaskFlowPlannerResolvesEmployeeBeforeDigest(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	f.profiles.profile.CapabilityRefs = nil
	f.directory.view.Configuration.Capabilities = nil
	configurationRef := f.directory.view.ExecutionReference()
	f.roles.lock.ReleaseID, f.roles.lock.ReleaseDigest = configurationRef.ReleaseID, configurationRef.Digest
	request := remotetask.CreateRequest{CreatedByUserID: "owner", WorkspaceID: "ws", FlowID: "employee-flow", FlowVersion: "1.0.0", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "shared"}}
	node := flowspec.WorkNode{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, Outputs: []string{"report"}}
	definition := flowregistry.Definition{Name: request.FlowID, Releases: []flowregistry.Release{{Version: "1.0.0", Digest: strings.Repeat("a", 64)}}}
	planner := taskFlowPlanner{employees: f.resolver, flows: fakePublishedFlows{definition: definition}, catalog: fakeFlowReleases{release: flowplanner.FlowRelease{WorkNodes: []flowspec.WorkNode{node}}}}
	ctx := identity.WithPrincipal(t.Context(), f.principal)
	active, skills, mcp, err := planner.releasePlanner(ctx, request, "shared", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := active.Plan(ctx, flowplanner.Request{TaskID: "task-employee", WorkspaceID: "ws", Intent: "Review", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"shared"}, Skills: skills, MCP: mcp}})
	if err != nil || flowplanner.VerifySnapshotDigest(snapshot) != nil {
		t.Fatalf("employee snapshot = %#v, %v", snapshot, err)
	}
	if snapshot.WorkNodes[0].Employee != nil || snapshot.WorkNodes[0].Prompt != "Review the frozen changes" || snapshot.WorkNodes[0].AgentRuntime.Name != "codex" || f.directory.prepares != 1 {
		t.Fatalf("employee not frozen before snapshot: %#v", snapshot)
	}
	f.directory.view.Lifecycle = employee.Retired
	if _, _, _, err := planner.releasePlanner(ctx, request, "shared", nil, nil); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("retired employee reached finalization: %v", err)
	}
}

func TestCopiedEmployeeCanonicalModelPersistsAndFreezes(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	f.profiles.profile.CapabilityRefs = nil
	f.directory.view.Configuration.Capabilities = nil
	configurationRef := f.directory.view.ExecutionReference()
	f.roles.lock.ReleaseID, f.roles.lock.ReleaseDigest = configurationRef.ReleaseID, configurationRef.Digest
	copied, err := f.resolver.definition(t.Context(), f.principal, "ws", "employee")
	if err != nil {
		t.Fatal(err)
	}
	registry := stageregistry.NewMemory()
	saved, err := registry.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "ws", Name: "copied", Spec: copied.Spec})
	if err != nil || saved.Draft.Spec.Model != "gateway/shared" || saved.Draft.Spec.Employee != nil {
		t.Fatalf("copied draft = %#v, %v", saved, err)
	}
	f.roles.lock.ManagedRole.Instructions = "upgraded"
	spec := saved.Draft.Spec
	node := flowspec.WorkNode{ID: "review", Title: spec.Title, Kind: flowspec.WorkNodeGenerated, Prompt: spec.Prompt, Model: spec.Model, AgentRuntime: spec.AgentRuntime, Outputs: []string{"report"}}
	request := remotetask.CreateRequest{CreatedByUserID: "owner", WorkspaceID: "ws", FlowID: "copied", FlowVersion: "1.0.0", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "shared"}}
	definition := flowregistry.Definition{Releases: []flowregistry.Release{{Version: "1.0.0", Digest: strings.Repeat("a", 64)}}}
	planner := taskFlowPlanner{employees: f.resolver, flows: fakePublishedFlows{definition: definition}, catalog: fakeFlowReleases{release: flowplanner.FlowRelease{WorkNodes: []flowspec.WorkNode{node}}}}
	ctx := identity.WithPrincipal(t.Context(), f.principal)
	active, _, _, err := planner.releasePlanner(ctx, request, "shared", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := active.Plan(ctx, flowplanner.Request{TaskID: "task-copy", WorkspaceID: "ws", Intent: "Review", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"shared"}}})
	if err != nil || snapshot.WorkNodes[0].Model != "shared" || snapshot.WorkNodes[0].Prompt != copied.Spec.Prompt {
		t.Fatalf("copied freeze = %#v, %v", snapshot, err)
	}
	other := []flowspec.WorkNode{{Model: "other/shared"}, {Model: "gateway/other"}, {Model: "gateway/shared"}}
	normalizeTaskModelReferences(other, request, "shared")
	if other[0].Model != "other/shared" || other[1].Model != "gateway/other" || other[2].Model != "shared" {
		t.Fatalf("canonical normalization crossed gateway/model: %#v", other)
	}
}

func TestEmployeeWorkNodeRejectsModelChangesSinceTaskCapabilityFreeze(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	lock := f.models.lock
	model := llmgateway.ResolvedModel{GatewayID: lock.GatewayID, GatewayRevision: lock.GatewayRevision, CredentialRevision: lock.CredentialRevision, Model: lock.LogicalModel, ProviderID: lock.ProviderID, ModelID: lock.ModelID, Protocol: "openai-responses"}
	request := remotetask.CreateRequest{Runtime: remotetask.RuntimeSelection{Revision: 1, RunnerImage: "runner"}, ExecutionCapabilities: sandboxPlanningCapabilities()}
	request.ExecutionCapabilities.Profile.Revision = remotetask.CloudExecutionProfileRevision(model, request.Runtime)
	if err := validateEmployeeTaskSnapshot(request, lock); err != nil {
		t.Fatal(err)
	}
	model.SupportedProtocols = []runnerv1.ModelProtocol{"openai-responses", "anthropic-messages"}
	request.PlanningModelProtocols = model.SupportedProtocols
	request.ExecutionCapabilities.Profile.Revision = remotetask.CloudExecutionProfileRevision(model, request.Runtime)
	if err := validateEmployeeTaskSnapshot(request, lock); err != nil {
		t.Fatal(err)
	}
	lock.CredentialRevision++
	if err := validateEmployeeTaskSnapshot(request, lock); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("changed gateway version accepted: %v", err)
	}
}

func TestExplicitFlowDoesNotOverwriteNonDefaultModel(t *testing.T) {
	t.Parallel()
	nodes := []flowspec.WorkNode{{ID: "review", Model: "employee-model"}, {ID: "build", Model: "task-default"}}
	selection := explicitFlowWorkNodes("flow", flowregistry.Release{}, nodes, "task-model")
	if selection.worknodes[0].Model != "employee-model" || selection.worknodes[1].Model != "task-model" {
		t.Fatalf("explicit model silently replaced: %#v", selection.worknodes)
	}
}

func TestEmployeeWorkNodeRejectsDifferentTaskGatewayAndProtocol(t *testing.T) {
	t.Parallel()
	f := newWorkNodeResolverFixture()
	selected := f.models.lock
	cases := []struct {
		name   string
		mutate func(*workspaceagent.ModelLock)
	}{
		{"gateway", func(m *workspaceagent.ModelLock) { m.GatewayID = "another" }},
		{"logical model", func(m *workspaceagent.ModelLock) { m.LogicalModel = "another" }},
		{"physical model", func(m *workspaceagent.ModelLock) { m.ModelID = "another" }},
		{"protocol", func(m *workspaceagent.ModelLock) { m.Protocol = "messages" }},
		{"gateway revision", func(m *workspaceagent.ModelLock) { m.GatewayRevision++ }},
		{"credential revision", func(m *workspaceagent.ModelLock) { m.CredentialRevision++ }},
		{"credential owner", func(m *workspaceagent.ModelLock) { m.CredentialUserID = "other" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			other := selected
			tc.mutate(&other)
			if err := f.resolver.sameTaskModel(t.Context(), remotetask.CreateRequest{}, other); !errors.Is(err, employee.ErrNotReady) {
				t.Fatalf("different Task model accepted: %v", err)
			}
		})
	}
	f.models.err = employee.ErrUnavailable
	if err := f.resolver.sameTaskModel(t.Context(), remotetask.CreateRequest{}, selected); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("task model authority failure = %v", err)
	}
}
