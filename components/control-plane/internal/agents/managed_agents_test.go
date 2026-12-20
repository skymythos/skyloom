package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type testPublishedResolver struct {
	specs    map[uint64]PublishedAgentSpec
	calls    []managedResolutionKey
	revoked  bool
	draining bool
	err      error
}

func (r *testPublishedResolver) Resolve(_ context.Context, p iam.Principal, workspace, agentID string, version uint64, newBinding bool) (PublishedAgentSpec, error) {
	r.calls = append(r.calls, managedResolutionKey{ref: automation.ManagedAgentReference{AgentID: agentID, Version: version}, newBinding: newBinding})
	if r.err != nil {
		return PublishedAgentSpec{}, r.err
	}
	if workspace != "w" || agentID != "published-agent" || r.specs[version].Model == "" {
		return PublishedAgentSpec{}, ErrNotFound
	}
	if r.revoked || r.draining && newBinding || p.SubjectID != "member" {
		return PublishedAgentSpec{}, ErrForbidden
	}
	return r.specs[version], nil
}

func publishedFixture() *testPublishedResolver {
	return &testPublishedResolver{specs: map[uint64]PublishedAgentSpec{
		1: {Model: "gateway::model", RuntimeID: "runtime", Protocol: "openai", RolePrompt: "private role", ExecutionDigest: "sha256:" + strings.Repeat("a", 64)},
		2: {Model: "gateway::model", RuntimeID: "runtime", Protocol: "openai", RolePrompt: "updated private role", ExecutionDigest: "sha256:" + strings.Repeat("b", 64)},
	}}
}

func managedDefinition(version uint64) automation.Definition {
	return automation.Definition{
		AuthoringVersion: automation.ManagedAgentAuthoring, ID: "managed", WorkspaceID: "w", Name: "Managed", ExecutionClass: "job", Activation: "manual",
		Graph: automation.Graph{WorkNodes: []automation.Node{
			{ID: "first", Name: "Review", Task: "Review {{{input.ref}}}", Timeout: "1m", Retries: "0",
				ManagedAgentRef: &automation.ManagedAgentReference{AgentID: "published-agent", Version: version},
				Inputs:          []automation.Field{{Name: "ref", Type: "string", Required: true}}, Outputs: []automation.Field{{Name: "report", Type: "string", Required: true}}},
			{ID: "second", Name: "Summarize", Task: "Summarize {{{input.review}}}", Timeout: "1m", Retries: "1",
				ManagedAgentRef: &automation.ManagedAgentReference{AgentID: "published-agent", Version: version},
				Inputs:          []automation.Field{{Name: "review", Type: "string", Required: true, Source: "worknode:first:report"}}},
		}, Edges: []automation.Edge{{Source: "first", Target: "second"}}},
	}
}

func TestManagedFlowCompilationAndExactVersionRecovery(t *testing.T) {
	store := &currentMemoryStore{}
	service := currentService(store)
	service.Agents = nil
	resolver := publishedFixture()
	service.PublishedAgents = resolver
	p := principal(iam.WorkspaceMember)
	def := managedDefinition(1)
	first, err := service.SaveCurrentFlow(t.Context(), p, def, 0)
	if err != nil {
		t.Fatal(err)
	}
	frozen := store.revision
	if frozen.Schema != automation.ManagedAgentVersion || automation.Verify(frozen) != nil || len(resolver.calls) != 1 || !resolver.calls[0].newBinding {
		t.Fatalf("freeze=%+v calls=%+v", frozen, resolver.calls)
	}
	if frozen.Definition.Graph.WorkNodes[0].RolePrompt != "private role" || frozen.Definition.Graph.WorkNodes[0].Prompt != def.Graph.WorkNodes[0].Task {
		t.Fatal("role and task were not kept separate")
	}
	assertAuthorOnly(t, first)
	assertAuthorOnly(t, frozen.AuthorView())
	if _, err := service.Invoke(t.Context(), p, "w", def.ID, 1, nil, "missing-required"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing required input: %v", err)
	}
	run, err := service.Invoke(t.Context(), p, "w", def.ID, 1, map[string]any{"ref": "PR 10"}, "run-one")
	if err != nil || len(run.Nodes) != 2 || run.Nodes[0].ManagedAgentRef.Version != 1 || run.Nodes[0].ExecutionDigest != resolver.specs[1].ExecutionDigest {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	if _, err = service.SaveCurrentFlow(t.Context(), p, managedDefinition(2), 1); err != nil {
		t.Fatal(err)
	}
	store.revision = frozen
	resolver.draining = true
	if _, err = service.SaveCurrentFlow(t.Context(), p, managedDefinition(2), 2); !errors.Is(err, ErrForbidden) {
		t.Fatalf("draining binding: %v", err)
	}
	if err = service.checkFrozenPlan(t.Context(), "w", run, frozen); err != nil || resolver.calls[len(resolver.calls)-1].ref.Version != 1 || resolver.calls[len(resolver.calls)-1].newBinding {
		t.Fatalf("frozen plan should use exact old release: %+v %v", resolver.calls, err)
	}
	altered := resolver.specs[1]
	altered.RolePrompt = "changed bytes at same release"
	resolver.specs[1] = altered
	if err = service.checkFrozenPlan(t.Context(), "w", run, frozen); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed execution bytes: %v", err)
	}
	resolver.revoked = true
	command := recovery.Command{Key: recovery.Key{WorkspaceID: "w", RunID: run.ID}, ActorID: p.SubjectID, ExpectedGeneration: 1}
	if _, _, err = service.authorizeRecovery(t.Context(), command); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked recovery: %v", err)
	}
	resolver.err = errors.New("backend offline")
	if _, _, err = service.authorizeRecovery(t.Context(), command); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("transient resolver failure: %v", err)
	}
}

func TestManagedFlowRejectsWrongAuthoringAndAssignmentInputs(t *testing.T) {
	service := currentService(&currentMemoryStore{})
	service.PublishedAgents = publishedFixture()
	p := principal(iam.WorkspaceMember)
	if _, err := service.SaveCurrentFlow(t.Context(), p, definition(), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("legacy write: %v", err)
	}
	def := managedDefinition(1)
	def.Graph.WorkNodes[0].MCPAllowedTools = map[string][]string{}
	if _, err := service.SaveFlow(t.Context(), p, def, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("injected policy: %v", err)
	}
	def = managedDefinition(1)
	def.Graph.WorkNodes[1].ManagedAgentRef = nil
	if _, err := service.SaveFlow(t.Context(), p, def, 0); err != nil {
		t.Fatalf("placeholder draft: %v", err)
	}
	if _, err := service.Check(t.Context(), p, def); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbound stored node check: %v", err)
	}
	if _, err := service.Check(t.Context(), p, managedDefinition(9)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown version check: %v", err)
	}
}

func assertAuthorOnly(t *testing.T, data any) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil || strings.Contains(string(raw), "private role") || strings.Contains(string(raw), `"executionDigest"`) ||
		strings.Contains(string(raw), `"agentRuntime"`) || strings.Contains(string(raw), `"prompt"`) ||
		strings.Contains(string(raw), `"model"`) || !strings.Contains(string(raw), `"managedAgentRef"`) {
		t.Fatalf("author projection: %s (%v)", raw, err)
	}
}

func TestManagedFlowPostgresPublishesAuthorRevisionAndTracksActiveBindings(t *testing.T) {
	store := coworkTestStore(t)
	ctx := t.Context()
	seedManagedAgentTables(t, store)
	service := currentService(store)
	service.PublishedAgents, service.Lifecycle = publishedFixture(), store
	p := principal(iam.WorkspaceMember)
	def := managedDefinition(1)
	if _, err := service.SaveCurrentFlow(ctx, p, def, 0); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetDefinition(ctx, "w", def.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertAuthorOnly(t, stored)
	revision, err := store.GetRevision(ctx, "w", def.ID, 1)
	if err != nil || automation.Verify(revision) != nil || revision.Definition.Graph.WorkNodes[0].RolePrompt != "private role" {
		t.Fatalf("stored revision=%+v err=%v", revision, err)
	}
	run, err := service.Invoke(ctx, p, "w", def.ID, 1, map[string]any{"ref": "PR 10"}, "run-one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveCurrentFlow(ctx, p, managedDefinition(2), 1); err != nil {
		t.Fatal(err)
	}
	uses, err := store.ListManagedAgentUsage(ctx, "w", "published-agent")
	if err != nil || len(uses) != 6 {
		t.Fatalf("usage=%+v err=%v", uses, err)
	}
	for _, usage := range uses {
		if usage.Kind == "run" && (usage.RunID != run.ID || usage.AgentVersion != 1) ||
			usage.Kind != "run" && usage.AgentVersion != 2 {
			t.Fatalf("usage should follow the actual new or frozen revision: %+v", usage)
		}
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO autopilot_managed_agent_release_availability VALUES ('w','published-agent',1,'revoked')`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Invoke(ctx, p, "w", def.ID, 1, map[string]any{"ref": "PR 10"}, "run-revoked"); !errors.Is(err, ErrConflict) {
		t.Fatalf("revocation committed before run insert was bypassed: %v", err)
	}
	if _, err := service.SaveCurrentFlow(ctx, p, def, 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("revocation committed before save was bypassed: %v", err)
	}
}

func seedManagedAgentTables(t *testing.T, store PostgresStore) {
	t.Helper()
	ctx := t.Context()
	_, err := store.Pool.Exec(ctx, `
		CREATE TABLE autopilot_managed_agents (
			workspace_id text NOT NULL,id text NOT NULL,deleted_at timestamptz, PRIMARY KEY(workspace_id,id));
		CREATE TABLE autopilot_managed_agent_versions (
			workspace_id text NOT NULL,agent_id text NOT NULL,version integer NOT NULL,
			PRIMARY KEY(workspace_id,agent_id,version));
		CREATE TABLE autopilot_managed_agent_release_availability (
			workspace_id text NOT NULL,agent_id text NOT NULL,version integer NOT NULL,availability text NOT NULL,
			PRIMARY KEY(workspace_id,agent_id,version));
		INSERT INTO autopilot_managed_agents VALUES ('w','published-agent',NULL);
		INSERT INTO autopilot_managed_agent_versions VALUES ('w','published-agent',1),('w','published-agent',2);
	`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestManagedFlowPostgresConversionPreservesOriginalDraftAndRestoresHistory(t *testing.T) {
	store := coworkTestStore(t)
	ctx := t.Context()
	seedManagedAgentTables(t, store)
	service := currentService(store)
	service.Lifecycle = store
	p := principal(iam.WorkspaceMember)
	legacy := definition()
	legacy.Graph.WorkNodes[0].Task = "Original task"
	legacy.Policy = &automation.Policy{MaxConcurrentRuns: 1}
	original, err := service.SaveCurrentFlow(ctx, p, legacy, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft := legacy
	draft.Name = "Original unpublished draft"
	if _, err := service.SaveFlow(ctx, p, draft, original.Revision); err != nil {
		t.Fatal(err)
	}
	service.PublishedAgents = publishedFixture()
	response, err := service.GetFlowConversionPreview(ctx, p, "w", legacy.ID, 0)
	if err != nil || response.ConversionPreview == nil || response.ConversionPreview.SourceRevision != 2 {
		t.Fatalf("conversion preview=%+v err=%v", response.ConversionPreview, err)
	}
	preview := *response.ConversionPreview
	candidate := preview.Candidate
	candidate.Graph.WorkNodes[0].ManagedAgentRef = &automation.ManagedAgentReference{AgentID: "published-agent", Version: 1}
	candidate.Name = "Client must not replace original author data"
	candidate.Policy = nil
	if _, err := service.SaveCurrentFlow(ctx, p, candidate, 2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("conversion without verified preview: %v", err)
	}
	if _, err := service.SaveCurrentFlow(ctx, p, candidate, 2, "stale-digests"); !errors.Is(err, ErrConflict) {
		t.Fatalf("conversion accepted mismatched source: %v", err)
	}
	saved, err := service.SaveCurrentFlow(ctx, p, candidate, 2, preview.SourceDigest)
	if err != nil || saved.Revision != 3 || saved.Name != draft.Name || saved.Policy == nil ||
		saved.Graph.WorkNodes[0].Task != legacy.Graph.WorkNodes[0].Task {
		t.Fatalf("converted original source=%+v err=%v", saved, err)
	}
	archived, err := store.GetArchivedDraft(ctx, "w", legacy.ID, 2)
	if err != nil || archived.Name != draft.Name || archived.AuthoringVersion != 0 || archived.Graph.WorkNodes[0].AgentRef == nil {
		t.Fatalf("archived original=%+v err=%v", archived, err)
	}
	restored, err := service.RestoreFlowRevision(ctx, p, "w", legacy.ID, 3, 1, "rollback-key")
	if err != nil || restored.Definition.Revision != 4 || restored.Definition.RunAs != p.SubjectID || restored.Schema != automation.Version {
		t.Fatalf("restored history=%+v err=%v", restored, err)
	}
	replay, err := service.RestoreFlowRevision(ctx, p, "w", legacy.ID, 3, 1, "rollback-key")
	if err != nil || replay.Digest != restored.Digest {
		t.Fatalf("rollback replay=%+v err=%v", replay, err)
	}
	record, err := service.GetFlow(ctx, p, "w", legacy.ID)
	if err != nil || record.AuthoringVersion != 2 || record.Revision != 4 || record.PublishedRevision == nil || *record.PublishedRevision != 4 {
		t.Fatalf("draft after rollback=%+v err=%v", record, err)
	}
	recoveredDraft, err := service.RestoreFlowDraft(ctx, p, "w", legacy.ID, 4, 2, "recover-key")
	if err != nil || recoveredDraft.Revision != 5 || recoveredDraft.AuthoringVersion != 0 || recoveredDraft.Name != draft.Name ||
		recoveredDraft.PublishedRevision == nil || *recoveredDraft.PublishedRevision != 4 {
		t.Fatalf("archived draft recovery=%+v err=%v", recoveredDraft, err)
	}
	recoveredDraft, err = service.RestoreFlowDraft(ctx, p, "w", legacy.ID, 4, 2, "recover-key")
	if err != nil || recoveredDraft.Revision != 5 {
		t.Fatalf("draft recovery replay=%+v err=%v", recoveredDraft, err)
	}
	if _, err := service.SaveCurrentFlow(ctx, p, recoveredDraft.Definition, 5); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restored legacy draft allowed unrestricted new publication: %v", err)
	}
}

func TestManagedFlowConversionBlocksUnsafeAutomaticCutover(t *testing.T) {
	service := currentService(&currentMemoryStore{})
	for _, kind := range []string{automation.TriggerSchedule, automation.TriggerEvent, automation.TriggerWebhook} {
		def := definition()
		def.Trigger = &automation.Trigger{Kind: kind}
		err := service.checkConversionRoutes(t.Context(), def)
		refusal, ok := errors.AsType[*ManagedAgentError](err)
		if !ok || refusal.Code != "cowork.managed_agent_conversion_requires_route_cutover" || !errors.Is(err, ErrConflict) {
			t.Fatalf("trigger %s: %v", kind, err)
		}
	}
}

func TestManagedTrialIsolationKeepsRequiredTypedUpstreamValues(t *testing.T) {
	def := managedDefinition(1)
	def.Graph.WorkNodes[0].ManagedAgentRef = nil
	def.Graph.WorkNodes[1].Inputs[0].Type = "number"
	scope := &TrialScope{TargetNodeID: "second"}
	if _, _, err := applyTrialScope(def, nil, scope); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing typed output: %v", err)
	}
	scope.UpstreamValues = map[string]map[string]any{"first": {"report": float64(42)}}
	projected, inputs, err := applyTrialScope(def, nil, scope)
	if err != nil || len(projected.Graph.WorkNodes) != 1 || inputs["trial-input-1"] != float64(42) ||
		projected.Graph.WorkNodes[0].Inputs[0].Source != "task:trial-input-1" || !projected.Graph.WorkNodes[0].Inputs[0].Required {
		t.Fatalf("scope=%+v inputs=%+v err=%v", projected, inputs, err)
	}
	service := currentService(&currentMemoryStore{})
	service.PublishedAgents = publishedFixture()
	p := principal(iam.WorkspaceMember)
	if _, err = service.compileDefinition(t.Context(), p, projected); err != nil {
		t.Fatal(err)
	}
	scope.UpstreamValues["first"]["report"] = "42"
	if _, _, err := applyTrialScope(def, nil, scope); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid typed output: %v", err)
	}
}

type recordingMCPEnvironments struct {
	*fakeEnvironments
	selections []*artifactruntime.Selection
}

func (r *recordingMCPEnvironments) ResolveRuntime(ctx context.Context, p iam.Principal, ws, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	r.selections = append(r.selections, selection)
	return r.fakeEnvironments.ResolveRuntime(ctx, p, ws, useID, selection)
}

func TestManagedFlowCompilesAndMaterializesWorkspaceMCP(t *testing.T) {
	store := &currentMemoryStore{}
	service := currentService(store)
	service.Agents = nil
	service.Capabilities = fixtureCatalog(environment().Capabilities)
	envs := &recordingMCPEnvironments{
		fakeEnvironments: &fakeEnvironments{
			environment: environment(),
			rendered:    json.RawMessage(`{"mcpServers":{"tickets":{"url":"https://tickets.example.com/mcp","headers":{"Authorization":"Bearer t"}}}}`),
		},
	}
	service.Environments = envs
	service.PublishedAgents = &testPublishedResolver{specs: map[uint64]PublishedAgentSpec{
		1: {
			Model:              "gateway::model",
			RuntimeID:          "runtime",
			Protocol:           "openai",
			RolePrompt:         "Use MCP",
			ExecutionDigest:    "sha256:" + strings.Repeat("a", 64),
			EnvironmentID:      "env-a",
			RequireEnvironment: true,
			Capabilities:       []automation.Capability{{Kind: automation.CapabilityMCP, Ref: testMCP, SHA256: digestB}},
			MCPToolPolicies:    map[string]map[string]string{testMCP: {"list_tickets": "allow", "delete_ticket": "deny"}},
		},
	}}

	p := principal(iam.WorkspaceMember)
	def := automation.Definition{
		AuthoringVersion: automation.ManagedAgentAuthoring,
		ID:               "managed-mcp",
		WorkspaceID:      "w",
		Name:             "Managed MCP",
		ExecutionClass:   "job",
		Activation:       "manual",
		Graph: automation.Graph{
			WorkNodes: []automation.Node{{
				ID:              "step1",
				Name:            "Step 1",
				Task:            "Handle tickets",
				Timeout:         "1m",
				Retries:         "0",
				ManagedAgentRef: &automation.ManagedAgentReference{AgentID: "published-agent", Version: 1},
			}},
		},
	}
	if _, err := service.SaveCurrentFlow(t.Context(), p, def, 0); err != nil {
		t.Fatalf("SaveCurrentFlow err = %v", err)
	}
	frozen := store.revision
	node := frozen.Definition.Graph.WorkNodes[0]
	if len(node.Capabilities) != 1 || node.Capabilities[0] != testMCP || node.MCPToolPolicies[testMCP]["delete_ticket"] != "deny" {
		t.Fatalf("compiled node = %+v", node)
	}
	run, err := service.Invoke(t.Context(), p, "w", def.ID, 1, nil, "run-mcp")
	if err != nil {
		t.Fatalf("Invoke err = %v", err)
	}
	mats, err := service.Materialize(t.Context(), run, frozen)
	if err != nil {
		t.Fatalf("Materialize err = %v", err)
	}
	if len(mats) != 1 || len(mats[0].MCPEndpoints) != 1 || mats[0].MCPEndpoints[0].URL != "https://tickets.example.com/mcp" {
		t.Fatalf("Materialize = %+v", mats)
	}
	if len(envs.selections) != 1 || !envs.selections[0].Artifacts[0].EnforceMCPToolPolicies || envs.selections[0].Artifacts[0].MCPToolPolicies["delete_ticket"] != "deny" {
		t.Fatalf("ResolveRuntime selection = %+v", envs.selections)
	}
}
