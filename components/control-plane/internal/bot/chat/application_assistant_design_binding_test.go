package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type deniedDesignAuthorizer struct{ deniedAsset string }

func (authorizer deniedDesignAuthorizer) AuthorizeDesignSession(_ context.Context, _ identity.Principal, workspaceID string, session workspaceagent.DesignSession) (workspaceagent.DesignSession, error) {
	if workspaceID == "" || session.AssetName == "" || session.BaseRevision == 0 {
		return workspaceagent.DesignSession{}, workspaceagent.ErrInvalid
	}
	if session.AssetName == authorizer.deniedAsset {
		return workspaceagent.DesignSession{}, workspaceagent.ErrForbidden
	}
	if session.ID == "" {
		session.ID = "authorized-" + session.AssetName
	}
	return session, nil
}

func newAssistantDesignBindingApplication(t *testing.T, authorizer workspaceagent.DesignSessionAuthorizer) (*workspaceagent.Application, *chattest.MemoryRepository, identity.Principal) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	application, err := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	if err != nil {
		t.Fatal(err)
	}
	if err = application.SetDesignSessionAuthorizer(authorizer); err != nil {
		t.Fatal(err)
	}
	return application, repository, identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
}

func failAssistantDesignTurn(t *testing.T, repository *chattest.MemoryRepository, accepted workspaceagent.Acceptance) {
	t.Helper()
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "test-worker", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.ID != accepted.Turn.ID {
		t.Fatalf("Claim() = %#v, %v; want Turn %s", lease, err, accepted.Turn.ID)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "fixture_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
}

func assistantDesignRequest(conversationID, key, text string, session *workspaceagent.DesignSession) workspaceagent.SubmitTurnRequest {
	return workspaceagent.SubmitTurnRequest{
		WorkspaceID: "workspace-a", ConversationID: conversationID, ConversationType: workspaceagent.ConversationTypeAssistantChat,
		Text: text, IdempotencyKey: key, DesignSession: session,
	}
}

func TestApplicationAssistantChatBindsDesignSessionPerTurnAcrossTerminalTurns(t *testing.T) {
	application, repository, principal := newAssistantDesignBindingApplication(t, applicationDesignAuthorizer{})
	flowA := &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "flow-a", BaseRevision: 1}
	first, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest("", "assistant-a", "edit A", flowA))
	if err != nil || first.Turn.DesignSession == nil || first.Turn.DesignSession.AssetName != "flow-a" {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	if _, _, err = application.CancelTurn(t.Context(), principal, workspaceagent.CancelTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, ExpectedRevision: first.Turn.Revision}); err != nil {
		t.Fatal(err)
	}

	withoutDesign, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest(first.Conversation.ID, "assistant-none", "general question", nil))
	if err != nil || withoutDesign.Turn.DesignSession != nil {
		t.Fatalf("withoutDesign=%#v err=%v", withoutDesign, err)
	}
	if _, _, err = application.CancelTurn(t.Context(), principal, workspaceagent.CancelTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: withoutDesign.Turn.ID, ExpectedRevision: withoutDesign.Turn.Revision}); err != nil {
		t.Fatal(err)
	}

	flowB := &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "flow-b", BaseRevision: 1}
	second, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest(first.Conversation.ID, "assistant-b", "edit B", flowB))
	if err != nil || second.Turn.DesignSession == nil || second.Turn.DesignSession.AssetName != "flow-b" {
		t.Fatalf("second=%#v err=%v", second, err)
	}
	failAssistantDesignTurn(t, repository, second)

	afterFailure, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest(first.Conversation.ID, "assistant-after-failure", "plain follow-up", nil))
	if err != nil || afterFailure.Turn.DesignSession != nil {
		t.Fatalf("afterFailure=%#v err=%v", afterFailure, err)
	}
	detail, err := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil || detail.Turns[0].DesignSession == nil || detail.Turns[0].DesignSession.AssetName != "flow-a" || detail.Turns[2].DesignSession == nil || detail.Turns[2].DesignSession.AssetName != "flow-b" {
		t.Fatalf("detail=%#v err=%v", detail.Turns, err)
	}
}

func TestApplicationAssistantChatAuthorizesEachNewDesignBinding(t *testing.T) {
	application, _, principal := newAssistantDesignBindingApplication(t, deniedDesignAuthorizer{deniedAsset: "restricted"})
	first, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest("", "authorized", "edit public", &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "public", BaseRevision: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = application.CancelTurn(t.Context(), principal, workspaceagent.CancelTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, ExpectedRevision: first.Turn.Revision}); err != nil {
		t.Fatal(err)
	}
	_, err = application.SubmitTurn(t.Context(), principal, assistantDesignRequest(first.Conversation.ID, "forbidden", "edit restricted", &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "restricted", BaseRevision: 1}))
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("SubmitTurn() error=%v, want ErrForbidden", err)
	}
}

func TestApplicationAssistantChatRetryFreezesSourceDesignBinding(t *testing.T) {
	for _, tc := range []struct {
		name, sourceAsset, requestedAsset string
		wantErr                           error
	}{
		{name: "source nil rejects a new binding", requestedAsset: "flow-b", wantErr: workspaceagent.ErrConflict},
		{name: "source A rejects removing binding", sourceAsset: "flow-a", wantErr: workspaceagent.ErrConflict},
		{name: "source A rejects B", sourceAsset: "flow-a", requestedAsset: "flow-b", wantErr: workspaceagent.ErrConflict},
		{name: "source A accepts A", sourceAsset: "flow-a", requestedAsset: "flow-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			application, repository, principal := newAssistantDesignBindingApplication(t, applicationDesignAuthorizer{})
			var sourceSession *workspaceagent.DesignSession
			if tc.sourceAsset != "" {
				sourceSession = &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: tc.sourceAsset, BaseRevision: 1}
			}
			source, err := application.SubmitTurn(t.Context(), principal, assistantDesignRequest("", "source", "retry this", sourceSession))
			if err != nil {
				t.Fatal(err)
			}
			failAssistantDesignTurn(t, repository, source)
			var requested *workspaceagent.DesignSession
			if tc.requestedAsset != "" {
				requested = &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: tc.requestedAsset, BaseRevision: 1}
			}
			retryRequest := assistantDesignRequest(source.Conversation.ID, "retry", "retry this", requested)
			retryRequest.RetryTurnID = source.Turn.ID
			retry, err := application.SubmitTurn(t.Context(), principal, retryRequest)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("SubmitTurn() error=%v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || retry.Turn.DesignSession == nil || source.Turn.DesignSession == nil || *retry.Turn.DesignSession != *source.Turn.DesignSession {
				t.Fatalf("retry=%#v source=%#v err=%v", retry.Turn.DesignSession, source.Turn.DesignSession, err)
			}
		})
	}
}

func TestApplicationAssistantChatDesignIdempotencyReturnsFrozenAcceptance(t *testing.T) {
	authorizer := &oneShotDesignAuthorizer{}
	application, _, principal := newAssistantDesignBindingApplication(t, authorizer)
	request := assistantDesignRequest("", "same-assistant-design", "edit flow", &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "flow-a", BaseRevision: 1})
	first, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil || authorizer.calls != 1 || second.Turn.ID != first.Turn.ID || second.Turn.DesignSession == nil || second.Turn.DesignSession.ID != "frozen-session" {
		t.Fatalf("second=%#v first=%#v err=%v", second, first, err)
	}
}
