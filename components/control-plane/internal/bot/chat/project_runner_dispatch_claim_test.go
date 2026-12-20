package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalAcceptInjectsOnlyTrustedRunnerDispatchClaim(t *testing.T) {
	var captured *api.ProjectDispatchClaim
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		Prepare: func(context.Context, workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, _ string, request api.Request) (api.Response, error) {
			captured = request.Accept.ProjectDispatch
			data, _ := json.Marshal(api.Acceptance{})
			return api.Response{Data: data}, nil
		}),
	})
	request := workspaceagent.AcceptRequest{CreateConversation: true, Conversation: workspaceagent.Conversation{Type: workspaceagent.ConversationTypeAgentSession, UserID: "user", WorkspaceID: "workspace"}, Job: workspaceagent.Job{IdempotencyKey: "key"}}
	claim := api.ProjectDispatchClaim{AuthorityEpoch: 4, OperationID: "operation", Fence: 7}
	ctx := context.WithValue(t.Context(), workspaceagent.RunnerDispatchClaimKey{}, claim)
	if _, err := repo.Accept(ctx, request); err != nil || captured == nil || *captured != claim {
		t.Fatalf("trusted claim lost: %+v %v", captured, err)
	}
	captured = &claim
	if _, err := repo.Accept(t.Context(), request); err != nil || captured != nil {
		t.Fatalf("ordinary acceptance gained claim: %+v %v", captured, err)
	}
}
