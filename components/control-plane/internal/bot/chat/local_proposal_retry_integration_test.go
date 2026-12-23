package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// TestLocalProposalCompletionRetryThroughRunnerRPC 覆盖实际本地仓储对 Runner fresh 和修订的映射。
func TestLocalProposalCompletionRetryThroughRunnerRPC(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "local-proposal-retry")
	conversation := workspaceagent.Conversation{ID: "local-conversation", UserID: user, WorkspaceID: ws, Type: workspaceagent.ConversationTypeAgentSession}
	proposal := workspaceagent.ActionProposal{ID: "local-proposal", ConversationID: conversation.ID, TurnID: "turn", UserID: user, WorkspaceID: ws, Kind: workspaceagent.ActionResourceCreate, Status: workspaceagent.ProposalPending, Revision: 1, Payload: json.RawMessage(`{}`)}
	key := ""
	var decisions, completions int
	doc := func() json.RawMessage {
		raw, _ := json.Marshal(proposal)
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		if key != "" {
			fields["_decisionKey"] = key
		}
		raw, _ = json.Marshal(fields)
		return raw
	}
	transport := localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		if owner != user {
			t.Fatalf("wrong owner: %s", owner)
		}
		switch q.Operation {
		case "locate":
			data, _ := json.Marshal(conversation)
			return api.Response{Data: data}, nil
		case "proposal.get":
			return api.Response{Data: doc()}, nil
		case "proposal.decide":
			decisions++
			if q.ExpectedRevision != 1 || q.IdempotencyKey != "stable" || q.Status != "approve" {
				t.Fatalf("unexpected decide request: %+v", q)
			}
			fresh := key == ""
			if fresh {
				key = q.IdempotencyKey
				proposal.Status = workspaceagent.ProposalApproved
				proposal.Decision = workspaceagent.ProposalApprove
				proposal.Revision++
			}
			data, _ := json.Marshal(map[string]any{"proposal": doc(), "fresh": fresh})
			return api.Response{Data: data}, nil
		case "proposal.complete":
			completions++
			if q.IdempotencyKey != key || q.WorkspaceID != ws {
				t.Fatalf("wrong complete: %+v", q)
			}
			if completions == 1 {
				return api.Response{}, errors.New("runner unavailable")
			}
			var result workspaceagent.ActionResult
			if err := json.Unmarshal(q.Value, &result); err != nil {
				t.Fatal(err)
			}
			proposal.Status = workspaceagent.ProposalApplied
			proposal.Revision++
			proposal.Result = &result
			return api.Response{Data: doc()}, nil
		default:
			t.Fatalf("unexpected operation: %s", q.Operation)
			return api.Response{}, nil
		}
	})
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	service, _ := workspaceagent.NewProposalService(repo)
	_ = service.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifierFunc(func(_ context.Context, _ identity.Principal, _ workspaceagent.ActionProposal, result workspaceagent.ActionResult) (workspaceagent.ActionResult, error) {
		result.Link = "/verified"
		return result, nil
	}))
	principal := identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	ctx := identity.WithPrincipal(t.Context(), principal)
	request := workspaceagent.CompleteActionFormRequest{WorkspaceID: ws, ProposalID: proposal.ID, ExpectedRevision: 1, IdempotencyKey: "stable", Result: workspaceagent.ActionResult{ResourceKind: "skill", ResourceID: "actual"}}
	if _, err := service.CompleteActionForm(ctx, principal, request); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("first failure: %v", err)
	}
	result, err := service.CompleteActionForm(ctx, principal, request)
	if err != nil || result.Status != workspaceagent.ProposalApplied || result.Revision != 3 || result.Result == nil || result.Result.Link != "/verified" || decisions != 2 || completions != 2 {
		t.Fatalf("retry: %+v decisions=%d completions=%d err=%v", result, decisions, completions, err)
	}
}
