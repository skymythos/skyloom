package application

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

var (
	errPlanningFixture = errors.New("planning fixture failure")
	flowReleaseDigest  = strings.Repeat("a", 64)
	templateDigest     = strings.Repeat("b", 64)
	skillDigest        = strings.Repeat("c", 64)
	mcpDigest          = strings.Repeat("d", 64)
)

type fakePublishedFlows struct {
	definition flowregistry.Definition
	err        error
}

func (f fakePublishedFlows) GetPublished(context.Context, string, string) (flowregistry.Definition, error) {
	return f.definition, f.err
}

type fakeFlowReleases struct {
	release flowplanner.FlowRelease
	err     error
	got     *flowplanner.ReleaseReference
}

func (f fakeFlowReleases) GetFlowRelease(_ context.Context, _ string, reference flowplanner.ReleaseReference) (flowplanner.FlowRelease, error) {
	if f.got != nil {
		*f.got = reference
	}
	return f.release, f.err
}

type fakeExplicitCapabilities struct {
	result capabilityregistry.ResolveResult
	err    error
	got    *capabilityregistry.ResolveRequest
}

func (f fakeExplicitCapabilities) Resolve(_ context.Context, _ identity.Principal, request capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	if f.got != nil {
		*f.got = request
	}
	return f.result, f.err
}

type fakeArtifactAuthorizer struct{ err error }

func (f fakeArtifactAuthorizer) AuthorizeArtifact(context.Context, identity.Principal, environmentconfig.ArtifactRef, environmentconfig.Action) error {
	return f.err
}

type failingGeneratedStore struct {
	planningstore.GeneratedStore
	err error
}

func (s failingGeneratedStore) GetGenerated(context.Context, string, string, uint64) (planningstore.GeneratedSnapshot, error) {
	return planningstore.GeneratedSnapshot{}, s.err
}

type unusedPlanningStore struct{ flowplanner.PlanningStore }

func sandboxPlanningCapabilities() *executionmanifest.ExecutionCapabilitySnapshot {
	capabilities := &executionmanifest.ExecutionCapabilitySnapshot{
		TargetKind: executionmanifest.ExecutionTargetSandbox, TargetID: "sandbox-1", ObservedAt: time.Now().UTC(),
		ManifestVersion: executionmanifest.APIVersion, Platform: "linux/amd64", Evidence: "declared",
		Profile: executionmanifest.ExecutionProfileCapabilities{
			ID: "coding", Revision: "profile-v1", RuntimeID: "claude", ModelID: "claude-sonnet", ModelSource: executionmanifest.ModelSourcePlatform,
			SupportedRuntimeIDs: []string{"pi"}, Unattended: true,
		},
		Features: executionmanifest.ExecutionFeatures{
			Skills: executionmanifest.CapabilitySupported, MCP: executionmanifest.CapabilitySupported,
			Subagents: executionmanifest.CapabilityUnsupported, SystemEnvironment: executionmanifest.CapabilityUnsupported,
		},
	}
	capabilities.Seal()
	return capabilities
}

func generatedPlanner(t *testing.T, err error) *flowplanner.Service {
	t.Helper()
	planner, newErr := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(_ context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		if err != nil {
			return flowplanner.Proposal{}, err
		}
		return flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: request.Request.Intent, Confidence: 0.9, Risk: flowplanner.RiskLow, WorkNodes: []flowspec.WorkNode{{ID: "design", Title: "Design", Kind: flowspec.WorkNodeGenerated, Prompt: "Write the design.", Model: "coding", Outputs: []string{"design"}}}}, nil
	})})
	if newErr != nil {
		t.Fatal(newErr)
	}
	return planner
}

func planningRequest(flowID string) remotetask.CreateRequest {
	request := remotetask.CreateRequest{WorkspaceID: "workspace-a", CreatedByUserID: "user-a", Title: "Ship the feature", FlowID: flowID, ExecutionCapabilities: sandboxPlanningCapabilities()}
	request.ModelRef.Model = "coding"
	request.Documents = []remotetask.TaskDocument{{Title: "Spec", Content: "Spec body"}}
	request.WorkItems = []remotetask.WorkItem{{Title: "Item one"}}
	return request
}

func creatorContext(t *testing.T) context.Context {
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
}

func TestTaskFlowPlannerPlansIntelligentFlowAndSavesSnapshot(t *testing.T) {
	t.Parallel()
	generated := planningstore.NewMemory()
	planner := taskFlowPlanner{generated: generated, planner: generatedPlanner(t, nil)}
	snapshot, err := planner.plan(t.Context(), planningRequest("intelligent"), "task-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Ship the feature", "Spec body", "Item one"} {
		if !strings.Contains(snapshot.Explanation, part) {
			t.Fatalf("intent %q misses %q", snapshot.Explanation, part)
		}
	}
	saved, err := generated.GetGenerated(t.Context(), "workspace-a", "task-a", 1)
	if err != nil || saved.Snapshot.SHA256 != snapshot.SHA256 {
		t.Fatalf("saved snapshot = %#v, error %v", saved, err)
	}
	again, err := planner.plan(t.Context(), planningRequest("intelligent"), "task-a")
	if err != nil || again.SHA256 != snapshot.SHA256 {
		t.Fatalf("retry snapshot = %#v, error %v", again, err)
	}
}

func TestTaskFlowPlannerSkipsSaveWhenPlanningStoreFinalizes(t *testing.T) {
	t.Parallel()
	generated := planningstore.NewMemory()
	planner := taskFlowPlanner{generated: generated, planner: generatedPlanner(t, nil), store: unusedPlanningStore{}}
	if _, err := planner.plan(t.Context(), planningRequest("intelligent"), "task-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := generated.GetGenerated(t.Context(), "workspace-a", "task-a", 1); err == nil {
		t.Fatal("saved a snapshot that the planning store finalizes")
	}
}

func TestTaskFlowPlannerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()
	stale := planningRequest("intelligent")
	stale.ExecutionCapabilities = nil
	localModel := planningRequest("intelligent")
	localModel.ModelSource = "unknown"
	for _, test := range []struct {
		name    string
		planner taskFlowPlanner
		request remotetask.CreateRequest
		want    string
	}{
		{"execution capabilities", taskFlowPlanner{generated: planningstore.NewMemory()}, stale, "resolve planning execution capabilities"},
		{"existing snapshot lookup", taskFlowPlanner{generated: failingGeneratedStore{err: errPlanningFixture}}, planningRequest("intelligent"), errPlanningFixture.Error()},
		{"model source", taskFlowPlanner{generated: planningstore.NewMemory(), planner: generatedPlanner(t, nil)}, localModel, "invalid"},
		{"planner", taskFlowPlanner{generated: planningstore.NewMemory(), planner: generatedPlanner(t, errPlanningFixture)}, planningRequest("intelligent"), errPlanningFixture.Error()},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := test.planner.plan(t.Context(), test.request, "task-a"); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("plan error = %v, want %q", err, test.want)
			}
		})
	}
}

func configuredRequest() remotetask.CreateRequest {
	request := planningRequest("intelligent")
	request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "env-a", Artifacts: []artifactruntime.Binding{
		{ID: "workspace:workspace-a:skill:review", Kind: "skill", Version: "1.0.0", TemplateVersion: "1"},
		{ID: "workspace:workspace-a:mcp:github", Kind: "mcp", Version: "2.0.0", TemplateVersion: "1"},
	}}
	return request
}

func TestTaskFlowPlannerConfiguredSelection(t *testing.T) {
	t.Parallel()
	planner := taskFlowPlanner{artifacts: fakeArtifactAuthorizer{}}
	skills, mcp, intent, err := planner.configuredSelection(creatorContext(t), configuredRequest(), []string{"title"})
	if err != nil || !slices.Equal(skills, []string{"review@1.0.0"}) || !slices.Equal(mcp, []string{"github@2.0.0"}) {
		t.Fatalf("selection = %v %v, error %v", skills, mcp, err)
	}
	if len(intent) != 2 || !strings.Contains(intent[1], "Skills=review@1.0.0; MCP=github@2.0.0") {
		t.Fatalf("intent = %#v", intent)
	}
	skills, mcp, intent, err = planner.configuredSelection(t.Context(), planningRequest("intelligent"), []string{"title"})
	if err != nil || skills != nil || mcp != nil || !slices.Equal(intent, []string{"title"}) {
		t.Fatalf("unconfigured selection = %v %v %v, error %v", skills, mcp, intent, err)
	}
	if _, _, _, err = planner.configuredSelection(t.Context(), configuredRequest(), nil); !errors.Is(err, capabilityregistry.ErrForbidden) {
		t.Fatalf("anonymous selection error = %v", err)
	}
	denied := taskFlowPlanner{generated: planningstore.NewMemory(), planner: generatedPlanner(t, nil), artifacts: fakeArtifactAuthorizer{err: errPlanningFixture}}
	if _, _, _, err = denied.configuredSelection(creatorContext(t), configuredRequest(), nil); !errors.Is(err, errPlanningFixture) {
		t.Fatalf("denied selection error = %v", err)
	}
	if _, err = denied.plan(creatorContext(t), configuredRequest(), "task-a"); err == nil {
		t.Fatal("plan accepted a denied artifact configuration")
	}
}

func releaseFixture() (flowregistry.Definition, flowplanner.FlowRelease) {
	definition := flowregistry.Definition{Releases: []flowregistry.Release{{Version: "0.9.0", Digest: strings.Repeat("e", 64)}, {Version: "1.0.0", Digest: flowReleaseDigest}}}
	release := flowplanner.FlowRelease{WorkNodes: []flowspec.WorkNode{
		{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "review-node", Version: "1.0.0", Digest: templateDigest}, Model: "task-default", Outputs: []string{"review"}, Skills: []string{"review@1.0.0"}, MCP: []string{"github"}},
	}}
	return definition, release
}

func releaseRequest() remotetask.CreateRequest {
	request := planningRequest("release-flow")
	request.FlowVersion = "1.0.0"
	return request
}

func TestTaskFlowPlannerFreezesSelectedRelease(t *testing.T) {
	t.Parallel()
	definition, release := releaseFixture()
	var gotReference flowplanner.ReleaseReference
	var gotResolve capabilityregistry.ResolveRequest
	planner := taskFlowPlanner{
		generated: planningstore.NewMemory(), planner: generatedPlanner(t, nil),
		flows: fakePublishedFlows{definition: definition}, catalog: fakeFlowReleases{release: release, got: &gotReference},
		capabilities: fakeExplicitCapabilities{got: &gotResolve, result: capabilityregistry.ResolveResult{Locks: []capabilityregistry.CapabilityLock{
			{Kind: capabilityregistry.KindSkill, Name: "review", Version: "1.0.0", SHA256: skillDigest},
			{Kind: capabilityregistry.KindMCP, Name: "github", Version: "2.0.0", SHA256: mcpDigest},
		}}},
	}
	active, skills, mcp, err := planner.releasePlanner(creatorContext(t), releaseRequest(), "coding", nil, nil)
	if err != nil || active == nil {
		t.Fatalf("release planner = %v, error %v", active, err)
	}
	if gotReference != (flowplanner.ReleaseReference{Name: "release-flow", Version: "1.0.0", Digest: flowReleaseDigest}) {
		t.Fatalf("release reference = %#v", gotReference)
	}
	wantReferences := []capabilityregistry.CapabilityReference{
		{Kind: capabilityregistry.KindSkill, Name: "review", Version: "1.0.0", Required: true},
		{Kind: capabilityregistry.KindMCP, Name: "github", Version: "latest", Required: true},
	}
	if gotResolve.WorkspaceID != "workspace-a" || !slices.Equal(gotResolve.References, wantReferences) {
		t.Fatalf("capability request = %#v", gotResolve)
	}
	if !slices.Equal(skills, []string{"review@1.0.0"}) || !slices.Equal(mcp, []string{"github"}) {
		t.Fatalf("selected = %v %v", skills, mcp)
	}
	proposal, err := active.Plan(t.Context(), flowplanner.Request{TaskID: "task-a", WorkspaceID: "workspace-a", Intent: "x", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, Skills: skills, MCP: mcp}})
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Source.Kind != flowplanner.SourceRelease || proposal.WorkNodes[0].Model != "coding" || len(proposal.AuthorizedAssets) != 4 {
		t.Fatalf("release snapshot = %#v", proposal)
	}
	if release.WorkNodes[0].Model != "task-default" {
		t.Fatal("release planner changed the catalog WorkNodes")
	}
	if _, err = planner.plan(creatorContext(t), releaseRequest(), "task-a"); err != nil {
		t.Fatalf("plan selected release: %v", err)
	}
}

func TestTaskFlowPlannerRejectsUnavailableRelease(t *testing.T) {
	t.Parallel()
	definition, release := releaseFixture()
	valid := taskFlowPlanner{flows: fakePublishedFlows{definition: definition}, catalog: fakeFlowReleases{release: release}, capabilities: fakeExplicitCapabilities{}}
	missingVersion := releaseRequest()
	missingVersion.FlowVersion = "2.0.0"
	withFlows := func(flows publishedFlowReader) taskFlowPlanner { p := valid; p.flows = flows; return p }
	withCatalog := func(catalog flowReleaseResolver) taskFlowPlanner { p := valid; p.catalog = catalog; return p }
	withCapabilities := func(capabilities explicitCapabilityResolver) taskFlowPlanner {
		p := valid
		p.capabilities = capabilities
		return p
	}
	for _, test := range []struct {
		name    string
		ctx     context.Context
		planner taskFlowPlanner
		request remotetask.CreateRequest
		want    error
	}{
		{"anonymous", t.Context(), valid, releaseRequest(), capabilityregistry.ErrForbidden},
		{"flow lookup", creatorContext(t), withFlows(fakePublishedFlows{err: errPlanningFixture}), releaseRequest(), errPlanningFixture},
		{"missing version", creatorContext(t), valid, missingVersion, flowregistry.ErrNotFound},
		{"catalog", creatorContext(t), withCatalog(fakeFlowReleases{err: errPlanningFixture}), releaseRequest(), errPlanningFixture},
		{"capabilities", creatorContext(t), withCapabilities(fakeExplicitCapabilities{err: errPlanningFixture}), releaseRequest(), errPlanningFixture},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := test.planner.releasePlanner(test.ctx, test.request, "coding", nil, nil); !errors.Is(err, test.want) {
				t.Fatalf("release planner error = %v, want %v", err, test.want)
			}
		})
	}
	planner := withFlows(fakePublishedFlows{err: errPlanningFixture})
	planner.generated, planner.planner = planningstore.NewMemory(), generatedPlanner(t, nil)
	if _, err := planner.plan(creatorContext(t), releaseRequest(), "task-a"); !errors.Is(err, errPlanningFixture) {
		t.Fatalf("plan error = %v", err)
	}
}
