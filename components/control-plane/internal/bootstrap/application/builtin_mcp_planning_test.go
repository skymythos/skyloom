package application

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	provision "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	flowcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/catalog"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPublishedFlowBuiltinMCPPlansAndProvisionsExactRelease(t *testing.T) {
	t.Parallel()
	ctx := creatorContext(t)
	definition := officialMCPs()[0]
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := assets.SetBuiltinMCPs([]assetlibrary.BuiltinMCPDefinition{definition}); err != nil {
		t.Fatal(err)
	}
	openBuiltinPoliciesForTest(t, assets)
	resolved, err := assets.ResolveCapability(ctx, identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: definition.ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	stages := stageregistry.NewMemory()
	stageSpec := stageregistry.Spec{
		Title:     "Official work",
		Model:     "coding",
		Skills:    nil,
		MCP:       []string{definition.ID + "@1.0.0"},
		Subagents: []stageregistry.SubagentSpec{},
		UnitGate:  "contract-check",
		Timeout:   "45 min",
		Prompt:    "Read current tasks",
	}
	stageDraft, err := stages.SaveDraft(ctx, stageregistry.SaveDraftRequest{
		WorkspaceID: "workspace-a", Name: "official-worknode",
		Spec: stageSpec,
	})
	if err != nil {
		t.Fatalf("save worknode: %v spec=%+v validate=%v", err, stageSpec, stageregistry.ValidateSpec(stageSpec))
	}
	if _, err := stages.Publish(ctx, stageregistry.PublishRequest{WorkspaceID: "workspace-a", Name: "official-worknode", ExpectedRevision: stageDraft.Draft.Revision, ExpectedTagRev: stageDraft.TagRev, Version: "1.0.0", Notes: "initial", UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
	flows := flowregistry.NewMemory()
	flowDraft, err := flows.SaveDraft(ctx, flowregistry.SaveDraftRequest{
		WorkspaceID: "workspace-a", Name: "official-flow",
		Spec: flowregistry.Spec{Title: "Official Flow", WorkNodes: []flowspec.WorkNode{{
			ID: "execute", Title: "Execute", Kind: flowspec.WorkNodeTemplate,
			Template: &flowspec.WorkNodeReference{Name: "official-worknode"}, Outputs: []string{"result"},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flows.Publish(ctx, flowregistry.PublishRequest{WorkspaceID: "workspace-a", Name: "official-flow", ExpectedRevision: flowDraft.Draft.Revision, ExpectedTagRevision: flowDraft.TagRevision, Version: "1.0.0", Notes: "initial", UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
	catalog, err := flowcatalog.New(flowcatalog.Config{Flows: flows, WorkNodes: stages})
	if err != nil {
		t.Fatal(err)
	}
	blobs := &managedAssetBlobs{values: map[string][]byte{}}
	legacy, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	planner := taskFlowPlanner{
		generated: planningstore.NewMemory(), planner: generatedPlanner(t, nil),
		flows: flows, catalog: catalog, capabilities: legacy, marketplace: assets,
	}
	request := planningRequest("official-flow")
	request.FlowVersion = "1.0.0"
	request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: definition.ID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	snapshot, err := planner.plan(ctx, request, "task-official-flow")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.WorkNodes) != 1 || !slices.Equal(snapshot.WorkNodes[0].MCP, []string{definition.ID + "@1.0.0"}) || snapshot.WorkNodes[0].Template == nil || snapshot.WorkNodes[0].Template.Version != "1.0.0" {
		t.Fatalf("template dependencies were not frozen: %+v", snapshot.WorkNodes)
	}
	found := false
	for _, authorized := range snapshot.AuthorizedAssets {
		if authorized.Kind == flowplanner.PlanningAssetMCP && authorized.Name == definition.ID && authorized.Version == "1.0.0" && authorized.Digest == resolved.Digest {
			found = true
		}
	}
	if !found {
		t.Fatalf("published MCP digest missing from snapshot: %+v", snapshot.AuthorizedAssets)
	}
	p, err := provision.New(provision.Config{
		WorkNodes: stages, Capabilities: legacy, Blobs: blobs, TokenKey: bytes.Repeat([]byte("k"), 32),
		RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://egress.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	p.UseMarketplace(assets, "https://gateway.example")
	result, err := p.Prepare(ctx, identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, provision.Request{
		TaskID: "task-official-flow", WorkspaceID: "workspace-a", FlowID: "official-flow", FlowVersion: "1.0.0",
		FrozenFlow: &snapshot, ArtifactConfiguration: request.ArtifactConfiguration,
	})
	if err != nil || len(result.Lock.RemoteMCP) != 1 || !result.Lock.RemoteMCP[0].MCPGateway || !slices.Equal(result.Lock.StageProfiles[0].MCP, []string{definition.ID}) {
		t.Fatalf("planned builtin MCP could not provision: result=%+v err=%v", result, err)
	}
	if result.Lock.RemoteMCP[0].Version != "1.0.0" || result.Lock.RemoteMCP[0].URL != "" || sandbox.ValidateCapabilityLock(result.Lock) == nil {
		t.Fatalf("incorrect Gateway lock: %+v", result.Lock.RemoteMCP[0])
	}
}

func TestPublishedFlowBuiltinMCPRejectsMissingMarketplace(t *testing.T) {
	t.Parallel()
	planner := taskFlowPlanner{}
	_, err := planner.lockedCapabilityAssets(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", []registry.CapabilityReference{{Kind: registry.KindMCP, Name: officialMCPs()[0].ID, Version: "1.0.0", Required: true}})
	if !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("missing marketplace accepted: %v", err)
	}
}

func TestPublishedRoleMCPKeepsAssetIDThroughEmployeeAndFlow(t *testing.T) {
	t.Parallel()
	definition := officialMCPs()[0]
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := assets.SetBuiltinMCPs([]assetlibrary.BuiltinMCPDefinition{definition}); err != nil {
		t.Fatal(err)
	}
	openBuiltinPoliciesForTest(t, assets)
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	ctx := identity.WithPrincipal(t.Context(), principal)
	resolved, err := assets.ResolveCapability(ctx, principal, "ws", automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: definition.ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	f := newWorkNodeResolverFixture()
	published := assetlibrary.ManagedCapabilityReference{Kind: "mcp", Name: definition.Name, AssetID: definition.ID, Version: "1.0.0", Digest: "sha256:" + resolved.Digest}
	f.roles.lock.ManagedRole.CapabilityRefs = []assetlibrary.ManagedCapabilityReference{published}
	profileRefs, err := selectPublishedCapabilities(f.roles.lock, nil)
	if err != nil || len(profileRefs) != 1 || profileRefs[0].AssetID != definition.ID {
		t.Fatalf("published identity lost in profile: %+v, %v", profileRefs, err)
	}
	f.profiles.profile.CapabilityRefs = profileRefs
	f.directory.view.Configuration.Capabilities = []employee.CapabilityRef{{Kind: published.Kind, Name: published.Name, AssetID: published.AssetID, Version: published.Version, Digest: published.Digest}}
	configurationRef := f.directory.view.ExecutionReference()
	f.roles.lock.ReleaseID, f.roles.lock.ReleaseDigest = configurationRef.ReleaseID, configurationRef.Digest
	f.profiles.profile.CapabilityDigest = collaborationrun.DigestCapabilityRefs(profileRefs)
	f.directory.view.Readiness.CapabilityRevision = f.profiles.profile.CapabilityDigest
	embedded, err := f.resolver.definition(ctx, principal, "ws", "employee")
	if err != nil || !slices.Equal(embedded.Spec.MCP, []string{definition.ID + "@1.0.0"}) {
		t.Fatalf("employee spec lost published identity: %+v, %v", embedded.Spec.MCP, err)
	}
	node := flowspec.WorkNode{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, Outputs: []string{"report"}}
	request := planningRequest("employee-flow")
	request.WorkspaceID, request.CreatedByUserID, request.FlowVersion = "ws", "owner", "1.0.0"
	request.ModelRef = llmgateway.ModelRef{GatewayID: "gateway", Model: "shared"}
	request.ExecutionCapabilities = nil
	request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: definition.ID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	flow := flowregistry.Release{Version: request.FlowVersion, Digest: strings.Repeat("a", 64)}
	planner := taskFlowPlanner{employees: f.resolver, flows: fakePublishedFlows{definition: flowregistry.Definition{Name: request.FlowID, Releases: []flowregistry.Release{flow}}}, catalog: fakeFlowReleases{release: flowplanner.FlowRelease{WorkNodes: []flowspec.WorkNode{node}}}, marketplace: assets}
	active, skills, mcp, err := planner.releasePlanner(ctx, request, "shared", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := active.Plan(ctx, flowplanner.Request{TaskID: "task-employee-mcp", WorkspaceID: "ws", Intent: "Review", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"shared"}, Skills: skills, MCP: mcp}})
	if err != nil || len(snapshot.WorkNodes) != 1 || !slices.Equal(snapshot.WorkNodes[0].MCP, []string{definition.ID + "@1.0.0"}) {
		t.Fatalf("employee Flow freeze lost published identity: %+v, %v", snapshot.WorkNodes, err)
	}
	if !slices.Contains(snapshot.AuthorizedAssets, flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetMCP, Name: definition.ID, Version: "1.0.0", Digest: resolved.Digest}) {
		t.Fatalf("Flow did not lock published release: %+v", snapshot.AuthorizedAssets)
	}
	blobs := &managedAssetBlobs{values: map[string][]byte{}}
	legacy, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	p, err := provision.New(provision.Config{WorkNodes: stageregistry.NewMemory(), Capabilities: legacy, Blobs: blobs, TokenKey: bytes.Repeat([]byte("k"), 32), RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://egress.example"})
	if err != nil {
		t.Fatal(err)
	}
	p.UseMarketplace(assets, "https://gateway.example")
	result, err := p.Prepare(ctx, principal, provision.Request{TaskID: "task-employee-mcp", WorkspaceID: "ws", FlowID: request.FlowID, FlowVersion: request.FlowVersion, FrozenFlow: &snapshot, ArtifactConfiguration: request.ArtifactConfiguration})
	if err != nil || len(result.Lock.RemoteMCP) != 1 || !result.Lock.RemoteMCP[0].MCPGateway {
		t.Fatalf("employee Flow binding failed: %+v, %v", result, err)
	}
}

func TestPublishedProfileAndExecutionCapabilityDigestsAgree(t *testing.T) {
	t.Parallel()
	ids := []string{"0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d01", "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d02"}
	profile := []collaborationrun.CapabilityRef{
		{Kind: "mcp", Name: "issues", AssetID: ids[1], Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)},
		{Kind: "mcp", Name: "issues", AssetID: ids[0], Version: "1.0.0", Digest: "sha256:" + strings.Repeat("b", 64)},
	}
	execution := make([]assetlibrary.ManagedCapabilityReference, 0, len(profile))
	for _, ref := range profile {
		execution = append(execution, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, AssetID: ref.AssetID, Version: ref.Version, Digest: ref.Digest})
	}
	if got, want := collaborationrun.DigestCapabilityRefs(profile), collaboration.CapabilitySnapshotDigest(execution); got != want {
		t.Fatalf("profile and execution disagree on exact assets: %s != %s", got, want)
	}
	legacy := []collaborationrun.CapabilityRef{{Kind: "mcp", Name: "issues", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}}
	legacyExecution := []assetlibrary.ManagedCapabilityReference{{Kind: legacy[0].Kind, Name: legacy[0].Name, Version: legacy[0].Version, Digest: legacy[0].Digest}}
	priorJSON := `[{"kind":"mcp","name":"issues","version":"1.0.0","digest":"` + legacy[0].Digest + `"}]`
	priorHash := sha256.Sum256([]byte(priorJSON))
	if got := collaborationrun.DigestCapabilityRefs(legacy); got != hex.EncodeToString(priorHash[:]) || got != collaboration.CapabilitySnapshotDigest(legacyExecution) {
		t.Fatalf("legacy digest changed: %s", got)
	}
}
