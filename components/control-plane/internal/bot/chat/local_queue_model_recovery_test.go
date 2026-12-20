package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func queueModelCatalog(lock workspaceagent.ModelLock) *fakePlatformAgentModels {
	return &fakePlatformAgentModels{
		resolved: llmgateway.ResolvedModel{Secret: "renewed-private-key"},
		available: []llmgateway.AvailableGateway{{ID: lock.GatewayID, Revision: lock.GatewayRevision, BaseURL: "https://frozen.invalid", Models: map[string]llmgateway.Model{
			lock.LogicalModel: {ProviderID: lock.ProviderID, ModelID: lock.ModelID, Protocol: runnerv1.ModelProtocol(lock.Protocol), SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocol(lock.Protocol)}, ContextWindowTokens: lock.ContextWindowTokens, MaxOutputTokens: lock.MaxOutputTokens},
		}}},
	}
}

// 使用真实 JSON 回读、排队消息选择、模型解析和 Prepare；只有 RPC 与凭据存储使用夹具。
func TestLocalQueueRestartRestoresPrivateModelEndpoint(t *testing.T) {
	for _, override := range []string{"", "https://model-override.invalid"} {
		t.Run(override, func(t *testing.T) {
			q := preparerAcceptRequest(false)
			q.Turn.Model.CredentialUserID = q.Conversation.UserID
			q.Turn.Status, q.Turn.MessageID, q.Turn.RequestSHA256 = workspaceagent.TurnQueued, "queued-message", "frozen-digest"
			q.Message.ID, q.Message.Role = "queued-message", "user"
			catalog := queueModelCatalog(q.Turn.Model)
			model := catalog.available[0].Models[q.Turn.Model.LogicalModel]
			model.BaseURL = override
			catalog.available[0].Models[q.Turn.Model.LogicalModel] = model
			models, _ := workspaceagent.NewPlatformModelResolver(catalog)
			preparer := newPreparerFixture(t, &preparerTransport{response: api.Response{Data: json.RawMessage(`{"messages":[]}`)}}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
			(*preparer.ModelsPtrForTest()) = models.Personal()
			body, err := json.Marshal(workspaceagent.ConversationDetail{Conversation: q.Conversation, Turns: []workspaceagent.Turn{q.Turn}, Messages: []workspaceagent.Message{q.Message}})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "baseUrl") || strings.Contains(string(body), "private-key") {
				t.Fatal("private model data leaked into conversation detail")
			}
			starts := 0
			r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Prepare: preparer.Prepare, Transport: localTransportFunc(func(_ context.Context, _ string, request api.Request) (api.Response, error) {
				if request.Operation == "get" {
					return api.Response{Data: body}, nil
				}
				if request.Operation != "start" || request.Accept.Turn.ID != q.Turn.ID || request.Accept.Message.ID != q.Message.ID || request.Accept.Turn.RequestSHA256 != q.Turn.RequestSHA256 {
					t.Fatal("queue restart replaced the accepted message or turn")
				}
				starts++
				endpoint := "https://frozen.invalid"
				if override != "" {
					endpoint = override
				}
				if request.Native.Model.BaseURL != llmgateway.RuntimeBaseURL(endpoint, runnerv1.ModelProtocol(q.Turn.Model.Protocol)) || request.Native.Model.APIKey != "renewed-private-key" || request.Native.Prompt != q.Message.Text {
					t.Fatal("private run did not preserve frozen execution inputs")
				}
				return api.Response{Data: json.RawMessage(`{}`)}, nil
			})})
			if err := r.RestartQueuedForTest(t.Context(), q.Conversation.UserID, q.Conversation.WorkspaceID, q.Conversation.ID); err != nil || starts != 1 {
				t.Fatalf("queue restart failed: starts=%d err=%v", starts, err)
			}
		})
	}
}

func TestPersonalModelEndpointRecoveryKeepsProtocolAndCredentialRevision(t *testing.T) {
	lock := testModelLock
	lock.CredentialUserID, lock.BaseURL, lock.Protocol = "user-a", "", modelconfig.ModelProtocolAnthropicMessages
	catalog := queueModelCatalog(lock)
	model := catalog.available[0].Models[lock.LogicalModel]
	model.Protocol = runnerv1.ModelProtocolOpenAIResponses
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}
	catalog.available[0].Models[lock.LogicalModel] = model
	catalog.resolved.CredentialRevision = lock.CredentialRevision + 1
	models, _ := workspaceagent.NewPlatformModelResolver(catalog)
	frozen, err := models.ResolvePersonal(personalModelContext(t), lock)
	if err != nil || frozen.Protocol != lock.Protocol || frozen.BaseURL != "https://frozen.invalid" {
		t.Fatalf("negotiated protocol changed: err=%v", err)
	}
	if len(catalog.credentialRequests) != 1 || catalog.credentialRequests[0].revision != lock.CredentialRevision {
		t.Fatal("recovery rotated the frozen credential")
	}
}

type revokedQueueModelCredential struct{ *fakePlatformAgentModels }

func (r revokedQueueModelCredential) ResolveUserCredential(context.Context, string, string, uint64) (string, error) {
	return "", llmgateway.ErrSecretUnavailable
}

func TestPersonalModelEndpointRecoveryDoesNotBypassRevokedCredential(t *testing.T) {
	lock := testModelLock
	lock.CredentialUserID, lock.BaseURL = "user-a", ""
	models, _ := workspaceagent.NewPlatformModelResolver(revokedQueueModelCredential{queueModelCatalog(lock)})
	if _, err := models.ResolvePersonal(personalModelContext(t), lock); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("revoked credential bypassed: %v", err)
	}
}

func TestPersonalModelEndpointRecoveryRejectsDriftBeforeCredentialLookup(t *testing.T) {
	for _, change := range []string{"gateway-revision", "provider", "model", "context", "output", "protocol", "missing", "catalog-error", "foreign-owner"} {
		t.Run(change, func(t *testing.T) {
			lock := testModelLock
			lock.CredentialUserID, lock.BaseURL = "user-a", ""
			catalog := queueModelCatalog(lock)
			gateway := &catalog.available[0]
			model := gateway.Models[lock.LogicalModel]
			switch change {
			case "gateway-revision":
				gateway.Revision++
			case "provider":
				model.ProviderID += "-changed"
			case "model":
				model.ModelID += "-changed"
			case "context":
				model.ContextWindowTokens++
			case "output":
				model.MaxOutputTokens++
			case "protocol":
				model.Protocol = runnerv1.ModelProtocolAnthropicMessages
				model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}
			case "missing":
				gateway.ID += "-missing"
			case "catalog-error":
				catalog.availableErr = errors.New("catalog unavailable")
			case "foreign-owner":
				lock.CredentialUserID = "another-user"
			}
			gateway.Models[lock.LogicalModel] = model
			models, _ := workspaceagent.NewPlatformModelResolver(catalog)
			if _, err := models.ResolvePersonal(personalModelContext(t), lock); err == nil {
				t.Fatal("changed or unauthorized model resumed")
			}
			if len(catalog.credentialRequests) != 0 {
				t.Fatal("credential read before endpoint and owner validation")
			}
		})
	}
}
