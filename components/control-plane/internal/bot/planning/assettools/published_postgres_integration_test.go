package planningasset

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	flowcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/catalog"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestPostgresPublishedFlowDiscoveryIgnoresLegacyDrafts proves the published
// catalog is independent from mutable drafts. Older installs can contain a
// draft with the obsolete `stages` field; it must remain visible (and fail
// closed) to management reads without preventing Task planning from reading a
// valid immutable release in the same workspace.
func TestPostgresPublishedFlowDiscoveryIgnoresLegacyDrafts(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	flows, err := flowregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	worknodes, err := stageregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if err = worknodes.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	workspaceID := fmt.Sprintf("planningasset-published-%x", time.Now().UnixNano())
	draftOnlyWorkspaceID := workspaceID + "-draft-only"
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_tags WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_releases WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_stage_tags WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_stage_releases WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_stage_definitions WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1`, draftOnlyWorkspaceID)
	})

	workNodeDraft, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{
		WorkspaceID: workspaceID, Name: "catalog-node", SuggestedVersion: "1.0.0",
		Spec: stageregistry.Spec{Title: "Catalog node", Model: "coding", Skills: []string{}, MCP: []string{}, UnitGate: "test", Timeout: "30 min", Prompt: "deliver"},
	})
	if err != nil {
		t.Fatal(err)
	}
	workNodeDefinition, err := worknodes.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: workspaceID, Name: "catalog-node", ExpectedRevision: workNodeDraft.Draft.Revision, ExpectedTagRev: workNodeDraft.TagRev, Version: "1.0.0", Notes: "initial", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	workNodeRelease := publishedWorkNode(t, workNodeDefinition, "1.0.0")

	flowDraft, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{
		WorkspaceID: workspaceID, Name: "published-flow", SuggestedVersion: "1.0.0",
		Spec: flowregistry.Spec{Title: "Published delivery", Description: "release summary must survive legacy drafts", WorkNodes: []flowspec.WorkNode{{ID: "deliver", Title: "Deliver", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "catalog-node", Version: workNodeRelease.Version, Digest: workNodeRelease.Digest}, Outputs: []string{"result"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	publishedDefinition, err := flows.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: workspaceID, Name: "published-flow", ExpectedRevision: flowDraft.Draft.Revision, ExpectedTagRevision: flowDraft.TagRevision, Version: "1.0.0", Notes: "published notes", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	publishedRelease := publishedFlow(t, publishedDefinition, "1.0.0")
	var storedSpec, storedDigest string
	if err = pool.QueryRow(t.Context(), `SELECT spec::text,digest FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2 AND version=$3`, workspaceID, "published-flow", publishedRelease.Version).Scan(&storedSpec, &storedDigest); err != nil {
		t.Fatal(err)
	}

	legacyDraft := json.RawMessage(`{"revision":2,"updatedAt":"2020-01-01T00:00:00Z","spec":{"title":"obsolete draft","stages":[]}}`)
	if _, err = pool.Exec(t.Context(), `UPDATE workflow_flow_definitions SET draft=$3 WHERE workspace_id=$1 AND name=$2`, workspaceID, "published-flow", legacyDraft); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workflow_flow_definitions(workspace_id,name,draft) VALUES($1,$2,$3)`, workspaceID, "legacy-draft-only", legacyDraft); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workflow_flow_definitions(workspace_id,name,draft) VALUES($1,$2,$3)`, draftOnlyWorkspaceID, "legacy-draft-only", legacyDraft); err != nil {
		t.Fatal(err)
	}
	var storedLegacyDraft string
	if err = pool.QueryRow(t.Context(), `SELECT draft::text FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, "published-flow").Scan(&storedLegacyDraft); err != nil {
		t.Fatal(err)
	}

	workflow, err := flowcatalog.New(flowcatalog.Config{Flows: flows, WorkNodes: worknodes})
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := capabilityregistry.New(capabilityregistry.NewMemory(), mustPlanningAssetBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{Flows: flows, Workflow: workflow, Capabilities: capabilities})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{workspaceID, draftOnlyWorkspaceID}}

	results, err := service.Search(t.Context(), principal, SearchRequest{WorkspaceID: workspaceID, Kind: KindFlow, Query: "published delivery"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Reference.Name != "published-flow" || results[0].Reference.Version != publishedRelease.Version || results[0].Reference.Digest != publishedRelease.Digest || results[0].Title != "Published delivery" || results[0].Description != "release summary must survive legacy drafts" {
		t.Fatalf("Search() = %#v", results)
	}
	if strings.Contains(fmt.Sprintf("%#v", results), "legacy-draft-only") {
		t.Fatalf("Search() exposed draft-only legacy Flow: %#v", results)
	}
	draftOnlyResults, err := service.Search(t.Context(), principal, SearchRequest{WorkspaceID: draftOnlyWorkspaceID, Kind: KindFlow})
	if err != nil || len(draftOnlyResults) != 0 {
		t.Fatalf("Search() in a workspace containing only a legacy draft = %#v, %v; want no catalog candidates", draftOnlyResults, err)
	}

	reference := results[0].Reference
	detail, err := service.Get(t.Context(), principal, GetRequest{WorkspaceID: workspaceID, Reference: reference})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Published delivery" || detail.Reference != reference || !strings.Contains(string(detail.Content), `"worknodes"`) {
		t.Fatalf("Get() = %#v", detail)
	}
	tampered := reference
	tampered.Digest = strings.Repeat("f", 64)
	if _, err = service.Get(t.Context(), principal, GetRequest{WorkspaceID: workspaceID, Reference: tampered}); !errors.Is(err, ErrDigestChanged) {
		t.Fatalf("Get() with a changed digest error = %v, want ErrDigestChanged", err)
	}

	factory, err := NewRuntimeSessionFactory(service)
	if err != nil {
		t.Fatal(err)
	}
	session, err := factory.NewPlanningToolSession(t.Context(), principal, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	searchPayload, err := session.ExecuteRuntimeTool(t.Context(), planningToolCall(workspaceID, flowplanner.PlanningToolFlowSearch, json.RawMessage(`{"query":"published delivery","workspaceId":"`+workspaceID+`"}`)))
	if err != nil || !strings.Contains(string(searchPayload), publishedRelease.Digest) {
		t.Fatalf("flow_search runtime-tool payload=%s, err=%v", searchPayload, err)
	}
	getArguments, err := json.Marshal(map[string]string{"workspaceId": workspaceID, "name": reference.Name, "version": reference.Version, "digest": reference.Digest})
	if err != nil {
		t.Fatal(err)
	}
	getPayload, err := session.ExecuteRuntimeTool(t.Context(), planningToolCall(workspaceID, flowplanner.PlanningToolFlowGet, getArguments))
	if err != nil || !strings.Contains(string(getPayload), `"title":"Published delivery"`) {
		t.Fatalf("flow_get runtime-tool payload=%s, err=%v", getPayload, err)
	}
	var retainedSpec, retainedDigest string
	if err = pool.QueryRow(t.Context(), `SELECT spec::text,digest FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2 AND version=$3`, workspaceID, "published-flow", publishedRelease.Version).Scan(&retainedSpec, &retainedDigest); err != nil {
		t.Fatal(err)
	}
	if retainedSpec != storedSpec || retainedDigest != storedDigest {
		t.Fatalf("published release mutated during discovery: spec %q -> %q, digest %q -> %q", storedSpec, retainedSpec, storedDigest, retainedDigest)
	}
	var retainedLegacyDraft string
	if err = pool.QueryRow(t.Context(), `SELECT draft::text FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, "published-flow").Scan(&retainedLegacyDraft); err != nil {
		t.Fatal(err)
	}
	if retainedLegacyDraft != storedLegacyDraft {
		t.Fatalf("legacy draft mutated during discovery: %q -> %q", storedLegacyDraft, retainedLegacyDraft)
	}

	if _, err = flows.List(t.Context(), workspaceID); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("management List() error = %v, want legacy draft decode failure", err)
	}
	if _, err = flows.Get(t.Context(), workspaceID, "published-flow"); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("management Get() error = %v, want legacy draft decode failure", err)
	}
	if _, err = service.Search(t.Context(), identity.Principal{SubjectID: "other", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"other"}}, SearchRequest{WorkspaceID: workspaceID, Kind: KindFlow}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace Search() error = %v, want ErrForbidden", err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workflow_flow_releases SET spec=$4 WHERE workspace_id=$1 AND name=$2 AND version=$3`, workspaceID, "published-flow", publishedRelease.Version, json.RawMessage(`{"title":"corrupt release","stages":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Search(t.Context(), principal, SearchRequest{WorkspaceID: workspaceID, Kind: KindFlow}); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("Search() with corrupt published release error = %v, want strict decode failure", err)
	}
}

func publishedFlow(t *testing.T, definition flowregistry.Definition, version string) flowregistry.Release {
	t.Helper()
	for _, release := range definition.Releases {
		if release.Version == version {
			return release
		}
	}
	t.Fatalf("published Flow %q missing from %#v", version, definition)
	return flowregistry.Release{}
}

func publishedWorkNode(t *testing.T, definition stageregistry.Definition, version string) stageregistry.Release {
	t.Helper()
	for _, release := range definition.Releases {
		if release.Version == version {
			return release
		}
	}
	t.Fatalf("published WorkNode %q missing from %#v", version, definition)
	return stageregistry.Release{}
}

func mustPlanningAssetBlobStore(t *testing.T) capabilityregistry.BlobStore {
	t.Helper()
	store, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func planningToolCall(workspaceID, name string, arguments json.RawMessage) agentruntime.RuntimeToolCall {
	return agentruntime.RuntimeToolCall{WorkspaceID: workspaceID, Name: name + "__" + flowplanner.PlanningToolVersion, Arguments: arguments}
}
