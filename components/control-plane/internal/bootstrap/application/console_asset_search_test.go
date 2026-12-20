package application

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestConsoleAssetSearchReturnsMetadataAndDescribedPublicationContract(t *testing.T) {
	t.Parallel()
	fixture := newConsoleEmployeeMarketFixture(t)
	tools, _, err := fixture.operations.ResolveTurnTools(t.Context(), fixture.identities.users["a"], "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	raw := consoleCall(t, tools, platformAssetsSearchTool, map[string]any{"query": "代码审查官", "kind": "agent"})
	var result struct {
		assetlibrary.SearchResult
		PublishContract struct {
			Operation struct {
				ID string `json:"operationId"`
			} `json:"operation"`
		} `json:"publishContract"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Total != 1 || result.HasMore || len(result.Assets) != 1 || result.PublishContract.Operation.ID != "marketplaceAssetPublish" {
		t.Fatalf("search=%s", raw)
	}
	match := result.Assets[0]
	if match.ID != fixture.asset.ID || match.Scope != assetlibrary.ScopePublic || match.WorkspaceID != "" || !match.CanMaintain || !match.HasDraft || match.DraftVersion != "1.0.0" || match.Revision != fixture.asset.Revision {
		t.Fatalf("resource metadata=%+v", match)
	}
	for _, content := range []string{"Review changes", `"instructions"`, `"content"`, "fixture-only-key"} {
		if strings.Contains(string(raw), content) {
			t.Fatalf("resource search leaked %q", content)
		}
	}
	if len(fixture.scopes) != 0 || fixture.gets != 0 || fixture.writes != 0 {
		t.Fatal("resource search unexpectedly dispatched platform handlers")
	}
}

func TestConsoleAssetSearchUsesCurrentIdentityAndRejectsWorkspaceOverride(t *testing.T) {
	t.Parallel()
	fixture := newConsoleEmployeeMarketFixture(t)
	tools, _, err := fixture.operations.ResolveTurnTools(t.Context(), fixture.identities.users["a"], "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	_, err = consoleInvokeRaw(t, tools, platformAssetsSearchTool, map[string]any{"query": "代码审查官", "workspaceId": "workspace-b"})
	if err == nil {
		t.Fatal("search accepted caller-selected Workspace")
	}
	actor := fixture.identities.users["a"]
	actor.Status = iam.UserSuspended
	fixture.identities.users["a"] = actor
	_, err = consoleInvokeRaw(t, tools, platformAssetsSearchTool, map[string]any{"query": "代码审查官"})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("revoked identity searched assets: %v", err)
	}
}

func TestConsoleAssetSearchDoesNotSupplyMissingPublicationNotes(t *testing.T) {
	t.Parallel()
	fixture := newConsoleEmployeeMarketFixture(t)
	actor := fixture.identities.users["a"]
	tools, _, err := fixture.operations.ResolveTurnTools(t.Context(), actor, "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	raw := consoleCall(t, tools, platformAssetsSearchTool, map[string]any{"query": "代码审查官", "kind": "agent"})
	var result assetlibrary.SearchResult
	if json.Unmarshal(raw, &result) != nil || len(result.Assets) != 1 {
		t.Fatalf("search=%s", raw)
	}
	asset := result.Assets[0]
	_, err = consoleInvokeRaw(t, tools, platformInvokeTool, map[string]any{"operationId": "marketplaceAssetPublish", "body": map[string]any{"assetId": asset.ID, "scope": asset.Scope, "version": asset.DraftVersion, "expectedRevision": asset.Revision}})
	if err == nil {
		t.Fatal("publication accepted without user-supplied notes")
	}
	current, err := fixture.service.Get(t.Context(), actor, asset.ID)
	if err != nil || len(current.Releases) != 0 || current.Revision != asset.Revision || fixture.writes != 0 {
		t.Fatalf("incomplete publication changed draft: err=%v writes=%d", err, fixture.writes)
	}
}

func TestConsoleAssetSearchIsWiredIntoProductionWorkerDependencies(t *testing.T) {
	stack := assembleSmokeStack(t)
	config := newWorkerDependencies(stack.rt.foundation, stack.rt.services, stack.rt.execution, stack.c)
	nativeOperations, ok := config.Worker.AssistantOperations.(*nativePlatformOperationTools)
	if !ok {
		t.Fatal("Worker did not receive the native platform operation resolver")
	}
	operations, ok := nativeOperations.TurnToolResolver.(*consoleAssetOperations)
	if !ok || operations.assets == nil || operations.assets != stack.rt.foundation.stores.marketplaceAssetService {
		t.Fatal("Worker did not receive the actual Marketplace asset service")
	}
	principal := iam.Principal{SubjectID: "a", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	tools, _, err := config.Worker.AssistantOperations.ResolveTurnTools(t.Context(), principal, "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == platformAssetsSearchTool {
			return
		}
	}
	t.Fatal("normal Assistant Worker has no asset resource search tool")
}
