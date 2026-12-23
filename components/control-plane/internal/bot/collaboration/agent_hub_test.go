package collaboration_test

import (
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
)

func TestAgentHubDiscoveryAndNewRecommendationsExcludeA2A(t *testing.T) {
	service, principal, managedID := newManagedExecutionTestService(t)
	marketplace := collaboration.GetMarketplace(service).(*assetlibrary.Service)
	legacy, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "external", DisplayName: "External", Content: testAgentCard()})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err = marketplace.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: legacy.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "historical", ExpectedRevision: legacy.Revision})
	if err != nil {
		t.Fatal(err)
	}
	found, err := service.Discover(t.Context(), principal, "workspace-a", "")
	if err != nil || len(found) != 1 || found[0].AssetID != managedID {
		t.Fatalf("catalog=%#v err=%v", found, err)
	}
	found, err = service.Discover(t.Context(), principal, "workspace-a", "External")
	if err != nil || len(found) != 0 {
		t.Fatalf("external search=%#v err=%v", found, err)
	}
	request := collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: legacy.ID, ReleaseVersion: "1.0.0", Reason: "join", IdempotencyKey: "blocked-user"}
	if _, err = service.RecommendByUser(t.Context(), principal, request); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("user recommendation=%v", err)
	}
	request.TurnID, request.IdempotencyKey = "turn-a", "blocked-main"
	if _, err = service.RecommendByMainAgent(t.Context(), principal, request); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("main recommendation=%v", err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Recommendations) != 0 || len(state.Sessions) != 0 {
		t.Fatalf("blocked recruitment changed state=%#v err=%v", state, err)
	}
	// 升级前推荐仍可回读和幂等回放，不触发新成员或重写原 Release。
	request.TurnID, request.IdempotencyKey = "", "historical"
	old, err := seedHistoricalA2ARecommendation(t, service, principal, request)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.RecommendByUser(t.Context(), principal, request)
	if err != nil || replay.ID != old.ID || replay.Agent.ReleaseID != old.Agent.ReleaseID {
		t.Fatalf("historical replay=%#v err=%v", replay, err)
	}
}
