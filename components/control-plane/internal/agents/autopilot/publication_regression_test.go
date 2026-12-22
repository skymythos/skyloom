package autopilot_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPublishedSessionResourcesRequireActualCaller(t *testing.T) {
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	publisher := memberPrincipal("publisher", "ws", iam.WorkspaceMember)
	caller := memberPrincipal("caller", "ws", iam.WorkspaceMember)
	other := memberPrincipal("other", "other-workspace", iam.WorkspaceMember)
	runtimeChecks := 0
	service := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: newFakeOrch(), ResolvePublishedModel: testPublicationModel,
		ResolveActivePrincipal: func(context.Context, string) (iam.Principal, error) { return publisher, nil },
		ResolvePublishedCapability: func(_ context.Context, p iam.Principal, _ string, _ automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			runtimeChecks++
			if p.SubjectID != publisher.SubjectID {
				return assetlibrary.ResolvedCapability{}, assetlibrary.ErrForbidden
			}
			return assetlibrary.ResolvedCapability{Name: "review", Digest: strings.Repeat("a", 64)}, nil
		},
		SignSkillDownloads: func(string, []string) (*automation.CapabilityDownloads, error) {
			return &automation.CapabilityDownloads{BaseURL: "https://packages.example", Token: "token"}, nil
		},
	}
	draft := validAgent("ws")
	draft.Model, draft.MCPBindings, draft.Skills = "gw::model", nil, []string{"skill/" + assetID + "@1.0.0"}
	draft, err := service.SaveAgent(t.Context(), publisher, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	releaseDraft(t, service, publisher, draft, "skill")
	runtimeChecks = 0
	for _, test := range []struct {
		name      string
		principal *iam.Principal
		actorID   string
	}{
		{name: "missing", actorID: publisher.SubjectID},
		{name: "mismatch", principal: &publisher, actorID: caller.SubjectID},
		{name: "wrong workspace", principal: &other, actorID: other.SubjectID},
		{name: "machine", actorID: "openapi:key"},
		{name: "external IM", actorID: "im:external"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			if test.principal != nil {
				ctx = iam.WithPrincipal(ctx, *test.principal)
			}
			if _, err := service.CreateSession(ctx, "ws", draft.ID, test.actorID, autopilot.CreateSessionInput{InitialMessage: "test"}); !errors.Is(err, autopilot.ErrForbidden) {
				t.Fatalf("create session = %v", err)
			}
		})
	}
	if runtimeChecks != 0 {
		t.Fatalf("unauthorized callers reached capability resolver %d times", runtimeChecks)
	}
	ctx := iam.WithPrincipal(t.Context(), caller)
	if _, err := service.CreateSession(ctx, "ws", draft.ID, caller.SubjectID, autopilot.CreateSessionInput{InitialMessage: "test"}); !errors.Is(err, autopilot.ErrForbidden) || runtimeChecks != 1 {
		t.Fatalf("actual caller's asset denial = %v (%d checks)", err, runtimeChecks)
	}
}

func TestEmployeeSkillsRefreshPreservesWholeDraftOnUnavailableSkill(t *testing.T) {
	ctx := t.Context()
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	a, b := "0549f699-d51f-46a1-a1c3-478614d8dcf8", "0549f699-d51f-46a1-a1c3-478614d8dcf9"
	digest := strings.Repeat("a", 64)
	config := &employee.Configuration{Instructions: "source one", Capabilities: []employee.CapabilityRef{
		{Kind: "skill", AssetID: a, Version: "1.2.3", Digest: digest}, {Kind: "skill", AssetID: b, Version: "1.2.3", Digest: digest},
	}}
	source := employee.Instance{EmployeeID: "employee", DisplayName: "Employee", OwnerUserID: owner.SubjectID, Kind: employee.Professional,
		Lifecycle: employee.Active, Revision: 1, Configuration: config}
	var skillBError error
	service := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), LoadEmployeeSource: func(context.Context, iam.Principal, string, string) (employee.Instance, error) { return source, nil },
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			if ref.AssetID == b && skillBError != nil {
				return assetlibrary.ResolvedCapability{}, skillBError
			}
			return assetlibrary.ResolvedCapability{Name: ref.AssetID, Digest: digest}, nil
		},
	}
	req := autopilot.EmployeeImportRequest{WorkspaceID: "ws", EmployeeID: "employee"}
	preview, err := service.PreviewEmployeeImport(ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := service.ApplyEmployeeImport(ctx, owner, autopilot.ApplyEmployeeImportRequest{
		EmployeeImportRequest: req, Revision: preview.Revision, ConfigurationDigest: preview.ConfigurationDigest, Fields: []string{"name", "skills"},
	})
	if err != nil || len(agent.Skills) != 2 {
		t.Fatalf("initial skill import = %+v, %v", agent, err)
	}
	baseline := bytes.Clone((*agent.ImportBaseline)["skills"])
	req.AgentID, req.ExpectedDraftRevision = agent.ID, agent.Revision
	config.Instructions = "source two"
	source.Revision++
	skillBError = assetlibrary.ErrForbidden
	preview, err = service.PreviewEmployeeImport(ctx, owner, req)
	if err != nil || slices.ContainsFunc(preview.Fields, func(field autopilot.EmployeeFieldChange) bool { return field.Field == "skills" }) ||
		!slices.ContainsFunc(preview.Unavailable, func(field autopilot.EmployeeUnavailableField) bool { return field.Field == "skills" }) {
		t.Fatalf("partial skill import offered: %+v, %v", preview, err)
	}
	apply := autopilot.ApplyEmployeeImportRequest{EmployeeImportRequest: req, Revision: preview.Revision, ConfigurationDigest: preview.ConfigurationDigest, Fields: []string{"skills"}}
	if _, err := service.ApplyEmployeeImport(ctx, owner, apply); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("apply unavailable skill field = %v", err)
	}
	apply.Fields = []string{"instructions"}
	updated, err := service.ApplyEmployeeImport(ctx, owner, apply)
	if err != nil || updated.Instructions != "source two" || !slices.Equal(updated.Skills, agent.Skills) || !bytes.Equal((*updated.ImportBaseline)["skills"], baseline) {
		t.Fatalf("other field refresh changed skill state: %+v, %v", updated, err)
	}
	skillBError = errors.New("temporary capability database failure")
	req.ExpectedDraftRevision = updated.Revision
	apply.ExpectedDraftRevision = updated.Revision
	if _, err := service.PreviewEmployeeImport(ctx, owner, req); !errors.Is(err, autopilot.ErrUnavailable) {
		t.Fatalf("temporary skill preview failure = %v", err)
	}
	if _, err := service.ApplyEmployeeImport(ctx, owner, apply); !errors.Is(err, autopilot.ErrUnavailable) {
		t.Fatalf("temporary skill apply failure = %v", err)
	}
}

func TestLegacyResponsibilityRequiresExplicitInstructionDecision(t *testing.T) {
	ctx := t.Context()
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	service := &autopilot.Service{Store: autopilot.NewMemoryStore(), ResolvePublishedModel: testPublicationModel}
	draft := validAgent("ws")
	draft.Model, draft.Instructions, draft.Responsibility, draft.MCPBindings = "gw::model", "", "old role prompt", nil
	draft, err := service.SaveAgent(ctx, owner, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := service.PreviewAgentRelease(ctx, owner, "ws", draft.ID)
	if err != nil || !preview.AutomationAvailable {
		t.Fatalf("fresh responsibility-only draft = %+v, %v", preview, err)
	}
	if _, err := service.PublishAgent(ctx, owner, "ws", draft.ID); err != nil {
		t.Fatal(err)
	}
	preview, err = service.PreviewAgentRelease(ctx, owner, "ws", draft.ID)
	if err != nil || preview.InteractionAvailable || !slices.Contains(preview.Blockers, "legacy_responsibility_requires_instruction_decision") {
		t.Fatalf("legacy responsibility-only preflight = %+v, %v", preview, err)
	}
	if _, err := service.PublishAgentRelease(ctx, owner, "ws", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "legacy", ExpectedDraftRevision: preview.DraftRevision, PreviewDigest: preview.PreviewDigest,
	}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("legacy responsibility-only publish = %v", err)
	}
	draft, err = service.GetAgent(ctx, owner, "ws", draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft.Responsibility = ""
	draft, err = service.SaveAgent(ctx, owner, draft, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	release := releaseDraft(t, service, owner, draft, "clear")
	if release.ExecutionSpec.Instructions != "" {
		t.Fatalf("cleared responsibility entered system instructions: %q", release.ExecutionSpec.Instructions)
	}
}

func TestEmployeeInitialImportRetainsValidMCPsOnPartialFailure(t *testing.T) {
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	ctx := iam.WithPrincipal(t.Context(), owner)
	const validID = "0549f699-d51f-46a1-a1c3-478614d8dcf1"
	const missingID = "0549f699-d51f-46a1-a1c3-478614d8dcf2"
	digest := strings.Repeat("b", 64)
	source := employee.Instance{
		EmployeeID: "emp-partial", DisplayName: "Partial", OwnerUserID: owner.SubjectID,
		Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1,
		Configuration: &employee.Configuration{Capabilities: []employee.CapabilityRef{
			{Kind: "mcp", AssetID: validID, Version: "1.0.0", Digest: digest},
			{Kind: "mcp", AssetID: missingID, Version: "1.0.0", Digest: digest},
		}},
	}
	service := &autopilot.Service{
		Store:              autopilot.NewMemoryStore(),
		LoadEmployeeSource: func(context.Context, iam.Principal, string, string) (employee.Instance, error) { return source, nil },
		GetPublishedAsset: func(_ context.Context, _ iam.Principal, id string) (assetlibrary.Asset, error) {
			if id == missingID {
				return assetlibrary.Asset{}, assetlibrary.ErrNotFound
			}
			return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindMCP, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0"}, nil
		},
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			if ref.AssetID == missingID {
				return assetlibrary.ResolvedCapability{}, assetlibrary.ErrNotFound
			}
			return assetlibrary.ResolvedCapability{Name: "valid-mcp", Digest: digest, MCP: &assetlibrary.RemoteMCP{}}, nil
		},
	}
	preview, err := service.PreviewEmployeeImport(ctx, owner, autopilot.EmployeeImportRequest{WorkspaceID: "ws", EmployeeID: "emp-partial"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(preview.Fields, func(f autopilot.EmployeeFieldChange) bool { return f.Field == "mcpBindings" }) {
		t.Fatalf("expected partial mcpBindings to be preserved on initial import: %+v", preview)
	}
	if !slices.ContainsFunc(preview.Unavailable, func(u autopilot.EmployeeUnavailableField) bool {
		return u.Field == "mcpBindings" && u.Reason == "workspace_mcp_unavailable"
	}) {
		t.Fatalf("expected workspace_mcp_unavailable warning: %+v", preview)
	}
}

func TestEmployeeImportResolvesRegistrySkillByWorkspaceName(t *testing.T) {
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	ctx := iam.WithPrincipal(t.Context(), owner)
	digest := strings.Repeat("d", 64)
	projectedID := automation.RegistrySkillAssetID("workspace_private:ws:skill:custom-skill")
	source := employee.Instance{
		EmployeeID: "emp-reg-skill", DisplayName: "RegSkill", OwnerUserID: owner.SubjectID,
		Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1,
		Configuration: &employee.Configuration{Capabilities: []employee.CapabilityRef{
			{Kind: "skill", Name: "custom-skill", Version: "1.0.1", Digest: "sha256:" + digest},
		}},
	}
	service := &autopilot.Service{
		Store:              autopilot.NewMemoryStore(),
		LoadEmployeeSource: func(context.Context, iam.Principal, string, string) (employee.Instance, error) { return source, nil },
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			if ref.Kind == automation.CapabilitySkill && ref.AssetID == projectedID && ref.Version == "1.0.1" {
				return assetlibrary.ResolvedCapability{Name: "custom-skill", Digest: digest}, nil
			}
			return assetlibrary.ResolvedCapability{}, assetlibrary.ErrNotFound
		},
	}
	preview, err := service.PreviewEmployeeImport(ctx, owner, autopilot.EmployeeImportRequest{WorkspaceID: "ws", EmployeeID: "emp-reg-skill"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(preview.Unavailable, func(u autopilot.EmployeeUnavailableField) bool { return u.Field == "skills" }) {
		t.Fatalf("unexpected skill unavailable warning: %+v", preview.Unavailable)
	}
	idx := slices.IndexFunc(preview.Fields, func(f autopilot.EmployeeFieldChange) bool { return f.Field == "skills" })
	if idx < 0 || !strings.Contains(string(preview.Fields[idx].Incoming), "skill/"+projectedID+"@1.0.1") {
		t.Fatalf("expected projected skill ref, got %+v", preview.Fields)
	}
}
