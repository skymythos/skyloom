package application

import (
	"context"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSelectTurnContractKeepsLegacyWorkAndUsesTheFusionBotForNewRequests(t *testing.T) {
	t.Parallel()
	owner := "owner"
	legacyRoot := collaborationrun.Root{ContractVersion: collaborationrun.ContractLegacy, State: collaborationrun.RootActive}
	fusionRoot := collaborationrun.Root{ContractVersion: collaborationrun.ContractFusionBot, State: collaborationrun.RootPaused}
	finished := collaborationrun.Root{ContractVersion: collaborationrun.ContractLegacy, State: collaborationrun.RootCompleted}
	cases := []struct {
		name     string
		pending  bool
		root     collaborationrun.Root
		found    bool
		agentBot string
		owner    string
		want     runtimebridge.TurnContract
	}{
		{name: "pending recommendation", pending: true, agentBot: workspaceagent.FusionBotAgentID, owner: owner, want: runtimebridge.TurnContractLegacy},
		{name: "in-flight legacy root", found: true, root: legacyRoot, agentBot: workspaceagent.FusionBotAgentID, owner: owner, want: runtimebridge.TurnContractLegacy},
		{name: "in-flight fusion root", found: true, root: fusionRoot, agentBot: "role-developer", owner: owner, want: runtimebridge.TurnContractFusion},
		{name: "finished legacy root on the fusion bot", found: true, root: finished, agentBot: workspaceagent.FusionBotAgentID, owner: owner, want: runtimebridge.TurnContractFusion},
		{name: "new fusion bot session", agentBot: workspaceagent.FusionBotAgentID, owner: owner, want: runtimebridge.TurnContractFusion},
		{name: "professional role session", agentBot: "role-developer", owner: owner, want: runtimebridge.TurnContractLegacy},
		{name: "other owner's fusion bot", agentBot: workspaceagent.FusionBotAgentID, owner: "other", want: runtimebridge.TurnContractLegacy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectTurnContract(tc.pending, tc.root, tc.found, tc.agentBot, tc.owner, owner); got != tc.want {
				t.Fatalf("contract = %d, want %d", got, tc.want)
			}
		})
	}
}

type contractMemberList struct {
	state collaboration.ConversationState
}

func (list contractMemberList) List(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error) {
	return list.state, nil
}

func (contractMemberList) Delegate(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{}, nil
}

func (contractMemberList) LookupInvocation(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{}, nil
}

func TestPendingRecommendationKeepsTheConfirmationContractBeforeRootLookup(t *testing.T) {
	t.Parallel()
	auto := &roleAutoRuntime{roles: contractMemberList{state: collaboration.ConversationState{Recommendations: []collaboration.Recommendation{{Status: collaboration.RecommendationPending}}}}}
	got, err := webLedBridge{auto: auto}.TurnContract(t.Context(), identity.Principal{SubjectID: "owner"}, "ws", "conv", "turn")
	if err != nil || got != runtimebridge.TurnContractLegacy {
		t.Fatalf("pending contract = %d %v", got, err)
	}
}
