package autopilot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testPublicationModel(context.Context, string, string) (string, managed.ModelSpec, error) {
	return "codex", managed.ModelSpec{ModelID: "provider-exact", Protocol: "openai_responses"}, nil
}

func TestPublishedAgentReleaseLifecycle(t *testing.T) {
	s := &autopilot.Service{Store: autopilot.NewMemoryStore(), ResolvePublishedModel: testPublicationModel, Orch: newFakeOrch()}
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	viewer := memberPrincipal("viewer", "ws", iam.WorkspaceViewer)
	draft := validAgent("ws")
	draft.MCPBindings = nil
	draft.Model, draft.Instructions = "gw::model", "private instructions"
	draft, err := s.SaveAgent(t.Context(), owner, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := releaseDraft(t, s, owner, draft, "first")
	draft, err = s.GetAgent(t.Context(), owner, "ws", draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft.Instructions = "second instructions"
	draft, err = s.SaveAgent(t.Context(), owner, draft, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	second := releaseDraft(t, s, owner, draft, "second")
	if first.ExecutionDigest == second.ExecutionDigest || second.Version != 2 {
		t.Fatalf("unexpected versions: %v %v", first.ExecutionDigest, second.ExecutionDigest)
	}
	exact, err := s.ResolvePublishedAgentVersion(t.Context(), viewer, "ws", draft.ID, 1)
	if err != nil || exact.Instructions != "private instructions" || exact.ModelRef != "gw::model" {
		t.Fatalf("exact resolution = %+v, %v", exact, err)
	}
	if _, err := s.GetAgent(t.Context(), viewer, "ws", draft.ID); !errors.Is(err, autopilot.ErrForbidden) {
		t.Fatalf("viewer draft read: %v", err)
	}
	if _, err := s.ListVersions(t.Context(), viewer, "ws", draft.ID); !errors.Is(err, autopilot.ErrForbidden) {
		t.Fatalf("viewer history read: %v", err)
	}
	if _, err := s.ResolvePublishedAgentVersion(t.Context(), viewer, "other", draft.ID, 1); !errors.Is(err, autopilot.ErrForbidden) {
		t.Fatalf("cross-workspace exact resolution: %v", err)
	}
	if err := s.SetReleaseAvailability(t.Context(), owner, "ws", draft.ID, 1, autopilot.ReleaseDraining); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolvePublishedAgentVersionForUse(t.Context(), owner, "ws", draft.ID, 1, true); !errors.Is(err, autopilot.ErrReleaseUnavailable) {
		t.Fatalf("draining new binding: %v", err)
	}
	if _, err := s.ResolvePublishedAgentVersionForUse(t.Context(), owner, "ws", draft.ID, 1, false); err != nil {
		t.Fatalf("draining existing binding: %v", err)
	}
	if err := s.SetReleaseAvailability(t.Context(), owner, "ws", draft.ID, 1, autopilot.ReleaseRevoked); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolvePublishedAgentVersionForUse(t.Context(), owner, "ws", draft.ID, 1, false); !errors.Is(err, autopilot.ErrReleaseUnavailable) {
		t.Fatalf("revoked existing binding: %v", err)
	}
	list, _, err := s.ListPublishedAgents(t.Context(), viewer, "ws", "", "")
	if err != nil || len(list) != 2 || list[0].Version != 2 || list[1].Reason != "version_revoked" {
		t.Fatalf("publication directory: %+v %v", list, err)
	}
}

func releaseDraft(t *testing.T, s *autopilot.Service, p iam.Principal, draft autopilot.ManagedAgent, key string) autopilot.ManagedAgentVersion {
	t.Helper()
	preview, err := s.PreviewAgentRelease(t.Context(), p, draft.WorkspaceID, draft.ID)
	if err != nil || !preview.AutomationAvailable || !preview.InteractionAvailable {
		t.Fatalf("publication preview: %+v %v", preview, err)
	}
	v, err := s.PublishAgentRelease(t.Context(), p, draft.WorkspaceID, draft.ID, autopilot.PublishInput{
		IdempotencyKey: key, ExpectedDraftRevision: preview.DraftRevision, PreviewDigest: preview.PreviewDigest,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPostgresAgentPublicationReplayAndRollback(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	st := autopilot.NewPostgresStore(pool)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := &autopilot.Service{Store: st, ResolvePublishedModel: testPublicationModel}
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	draft := validAgent("ws")
	draft.MCPBindings = nil
	draft.Model = "gw::model"
	draft, err = s.SaveAgent(ctx, owner, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewAgentRelease(ctx, owner, "ws", draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	input := autopilot.PublishInput{ExpectedDraftRevision: preview.DraftRevision, PreviewDigest: preview.PreviewDigest, IdempotencyKey: "replace-me"}
	if _, err := pool.Exec(ctx, `ALTER TABLE autopilot_managed_agent_publish_receipts ADD CONSTRAINT forced_failure CHECK (false)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishAgentRelease(ctx, owner, "ws", draft.ID, input); err == nil {
		t.Fatal("expected receipt write to fail")
	}
	if _, err := st.LatestVersion(ctx, "ws", draft.ID); !errors.Is(err, autopilot.ErrNotFound) {
		t.Fatalf("rollback left version: %v", err)
	}
	head, err := st.GetAgent(ctx, "ws", draft.ID)
	if err != nil || head.Revision != draft.Revision || head.PublishedVersion != nil || !head.HasDraftChanges {
		t.Fatalf("rollback left draft head: %+v %v", head, err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE autopilot_managed_agent_publish_receipts DROP CONSTRAINT forced_failure`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			v, err := s.PublishAgentRelease(ctx, owner, "ws", draft.ID, input)
			if err != nil || v.Version != 1 {
				t.Errorf("same-key publication: version=%d err=%v", v.Version, err)
			}
		})
	}
	wg.Wait()
	changed := input
	changed.ExpectedDraftRevision++
	if _, err := s.PublishAgentRelease(ctx, owner, "ws", draft.ID, changed); !errors.Is(err, autopilot.ErrIdempotencyKey) {
		t.Fatalf("same key, different revision: %v", err)
	}
	changed.IdempotencyKey, changed.ExpectedDraftRevision = "new", input.ExpectedDraftRevision
	if _, err := s.PublishAgentRelease(ctx, owner, "ws", draft.ID, changed); !errors.Is(err, autopilot.ErrReleaseChanged) {
		t.Fatalf("stale draft: %v", err)
	}
	list, _, err := s.ListPublishedAgents(ctx, owner, "ws", "", "")
	if err != nil || len(list) != 1 || list[0].Compatibility != "available" {
		t.Fatalf("published directory: %+v %v", list, err)
	}
	verifyPostgresAgentUsageBlocksDeletion(t, pool, s, owner, draft)
	if err := s.DeleteAgent(ctx, owner, "ws", draft.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishAgentRelease(ctx, owner, "ws", draft.ID, input); !errors.Is(err, autopilot.ErrNotFound) {
		t.Fatalf("deleted release receipt: %v", err)
	}
}

func verifyPostgresAgentUsageBlocksDeletion(t *testing.T, pool *pgxpool.Pool, service *autopilot.Service, owner iam.Principal, draft autopilot.ManagedAgent) {
	t.Helper()
	ctx := t.Context()
	if err := (agentsservice.PostgresStore{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	graph := map[string]any{"workGraph": map[string]any{"workNodes": []any{
		map[string]any{"id": "review", "managedAgentRef": map[string]any{"agentId": draft.ID, "version": 1}},
	}}}
	body, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cowork_dag_definitions(workspace_id,id,revision,body) VALUES($1,'flow',1,$2)`, draft.WorkspaceID, body); err != nil {
		t.Fatal(err)
	}
	usage, err := service.ListAgentUsage(ctx, owner, draft.WorkspaceID, draft.ID, 1)
	if err != nil || len(usage) != 1 || usage[0].DefinitionID != "flow" || usage[0].NodeID != "review" || usage[0].Kind != "draft" {
		t.Fatalf("active references: %+v %v", usage, err)
	}
	if err := service.DeleteAgent(ctx, owner, draft.WorkspaceID, draft.ID); !errors.Is(err, autopilot.ErrAgentInUse) {
		t.Fatalf("deleting Agent referenced by a draft: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cowork_dag_definitions WHERE workspace_id=$1 AND id='flow'`, draft.WorkspaceID); err != nil {
		t.Fatal(err)
	}
}

func TestImportEmployeePreviewRefreshAndSkillFreeze(t *testing.T) {
	ctx := t.Context()
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	const id = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	digest := strings.Repeat("a", 64)
	config := &employee.Configuration{Instructions: "source one", DefaultModel: &employee.ModelRef{GatewayID: "gw", Model: "model"},
		Capabilities: []employee.CapabilityRef{{Kind: "skill", AssetID: id, Version: "1.2.3", Digest: digest}}}
	source := employee.Instance{EmployeeID: "employee", DisplayName: "Employee", OwnerUserID: owner.SubjectID, Kind: employee.Professional,
		Lifecycle: employee.Active, Revision: 1, Configuration: config}
	orch := newFakeOrch()
	s := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, ResolvePublishedModel: testPublicationModel,
		LoadEmployeeSource: func(context.Context, iam.Principal, string, string) (employee.Instance, error) { return source, nil },
		ResolvePublishedCapability: func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{Name: "review", Digest: digest}, nil
		},
		SignSkillDownloads: func(string, []string) (*automation.CapabilityDownloads, error) {
			return &automation.CapabilityDownloads{BaseURL: "https://packages.example", Token: "token"}, nil
		},
	}
	req := autopilot.EmployeeImportRequest{WorkspaceID: "ws", EmployeeID: "employee"}
	preview, err := s.PreviewEmployeeImport(ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	apply := autopilot.ApplyEmployeeImportRequest{EmployeeImportRequest: req, Revision: preview.Revision, ConfigurationDigest: preview.ConfigurationDigest,
		Fields: []string{"name", "instructions", "model", "skills"}}
	source.Revision++
	if _, err := s.ApplyEmployeeImport(ctx, owner, apply); !errors.Is(err, autopilot.ErrEmployeeSourceChanged) {
		t.Fatalf("stale employee import: %v", err)
	}
	preview, err = s.PreviewEmployeeImport(ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	apply.Revision, apply.ConfigurationDigest = preview.Revision, preview.ConfigurationDigest
	agent, err := s.ApplyEmployeeImport(ctx, owner, apply)
	if err != nil || agent.EmployeeSource == nil || agent.Instructions != "source one" || len(agent.Skills) != 1 {
		t.Fatalf("employee import: %+v %v", agent, err)
	}
	release := releaseDraft(t, s, owner, agent, "frozen")
	if _, err := s.CreateSession(iam.WithPrincipal(ctx, owner), "ws", agent.ID, owner.SubjectID, autopilot.CreateSessionInput{InitialMessage: "task"}); err != nil {
		t.Fatal(err)
	}
	node := orch.lastSubmitted.Nodes[0]
	if node.Model.Instructions != "source one" || node.Prompt != "task" || len(node.Materialize.Packages) != 1 || node.Materialize.Packages[0].Digest != digest {
		t.Fatalf("session node %v", node)
	}
	agent, err = s.GetAgent(ctx, owner, "ws", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	agent.Instructions = "own change"
	agent, err = s.SaveAgent(ctx, owner, agent, agent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	source.Revision++
	config.Instructions = "source change"
	req.AgentID, req.ExpectedDraftRevision = agent.ID, agent.Revision
	preview, err = s.PreviewEmployeeImport(ctx, owner, req)
	if err != nil || !slicesContainConflict(preview.Fields) {
		t.Fatalf("refresh conflict: %+v %v", preview.Fields, err)
	}
	digest = strings.Repeat("b", 64)
	if _, err := s.ResolvePublishedAgentVersion(ctx, owner, "ws", agent.ID, release.Version); !errors.Is(err, autopilot.ErrReleaseUnavailable) {
		t.Fatalf("changed Skill digest: %v", err)
	}
}

func TestImportEmployeeClassifiesMCPCredentialModes(t *testing.T) {
	ctx := t.Context()
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	const oboMCPID = "0549f699-d51f-46a1-a1c3-478614d8dcf9"
	const wsMCPID = "0549f699-d51f-46a1-a1c3-478614d8dcfa"
	digest := strings.Repeat("c", 64)
	config := &employee.Configuration{
		Instructions: "use mcp",
		DefaultModel: &employee.ModelRef{GatewayID: "gw", Model: "model"},
		Capabilities: []employee.CapabilityRef{
			{Kind: "mcp", AssetID: oboMCPID, Version: "1.0.0", Digest: "sha256:" + digest},
			{Kind: "mcp", AssetID: wsMCPID, Version: "1.0.0", Digest: "sha256:" + digest},
		},
	}
	source := employee.Instance{
		EmployeeID: "emp-mcp", DisplayName: "MCP Employee", OwnerUserID: owner.SubjectID,
		Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1, Configuration: config,
	}
	s := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), ResolvePublishedModel: testPublicationModel,
		LoadEmployeeSource: func(context.Context, iam.Principal, string, string) (employee.Instance, error) { return source, nil },
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: true}, nil
		},
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			authType := "header"
			if ref.AssetID == oboMCPID {
				authType = "oauth"
			}
			return assetlibrary.ResolvedCapability{
				Name: "docs", Digest: digest,
				MCP: &assetlibrary.RemoteMCP{Name: "docs", Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: authType}}},
			}, nil
		},
	}
	req := autopilot.EmployeeImportRequest{WorkspaceID: "ws", EmployeeID: "emp-mcp"}
	preview, err := s.PreviewEmployeeImport(ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Unavailable) != 0 {
		t.Fatalf("unexpected unavailable fields: %+v", preview.Unavailable)
	}
	saved, err := s.ApplyEmployeeImport(ctx, owner, autopilot.ApplyEmployeeImportRequest{
		EmployeeImportRequest: req,
		Revision:              preview.Revision,
		ConfigurationDigest:   preview.ConfigurationDigest,
		Fields:                []string{"name", "instructions", "model", "mcpBindings"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.MCPBindings) != 2 ||
		saved.MCPBindings[0].MCPID != "mcp/"+oboMCPID+"@1.0.0" || saved.MCPBindings[0].CredentialMode != autopilot.CredentialModeOBO ||
		saved.MCPBindings[1].MCPID != "mcp/"+wsMCPID+"@1.0.0" || saved.MCPBindings[1].CredentialMode != autopilot.CredentialModeWorkspace {
		t.Fatalf("imported mcpBindings = %+v", saved.MCPBindings)
	}
}

func slicesContainConflict(fields []autopilot.EmployeeFieldChange) bool {
	for _, f := range fields {
		if f.Field == "instructions" && f.Status == "conflict" && string(f.Baseline) == `"source one"` && string(f.Current) == `"own change"` && string(f.Incoming) == `"source change"` {
			return true
		}
	}
	return false
}
