package application

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestSkyBotOfficialKeyChatUsesNativeSandboxRunner(t *testing.T) {
	const key = "synthetic-personal-deepseek-key"
	const gatewayID, modelID = "personal-deepseek", "deepseek-v4-flash"
	f := newProjectThreadRunnerFixture(t)
	owner := identity.WithPrincipal(t.Context(), f.owner)
	hosted, pool := f.databaseWithPool()
	credentials := llmgateway.NewPostgresRepository(pool)
	if err := credentials.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	registry := llmgateway.NewService(credentials, moduleTestKeyProvider(t))
	saved, err := registry.SetPersonalModelKey(owner, llmgateway.SetCredentialRequest{GatewayID: gatewayID, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ResolvePlatformCredential(owner, gatewayID, saved.Revision); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("official personal Key was obtainable as a platform credential: %v", err)
	}
	models, err := workspaceagent.NewPlatformModelResolver(registry)
	if err != nil {
		t.Fatal(err)
	}

	observed := make(chan officialRunnerModelCall, 1)
	hub, err := conversationworkspace.New(conversationworkspace.Config{
		AgentSessionModels: observeOfficialRunnerModel{observed: observed},
		ResolveRuntime: func(context.Context, identity.Principal) (conversationworkspace.RuntimeAccess, error) {
			return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{
				BaseURL: "http://" + f.address.Load().(string), Generation: 7,
			}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	principals := fixtureClonePrincipals{owner: f.owner}
	client := hub.AgentConversations(principals.ResolveActivePrincipal)
	modes, err := workspaceagent.NewActionModeService(hosted)
	if err != nil {
		t.Fatal(err)
	}
	memory := officialRunnerMemory{}
	preparer, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals: principals, Models: models.Personal(), PersonalMemory: memory, ActionModes: modes, Transport: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	local, err := workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{
		Repository: hosted, Transport: client, Prepare: preparer.Prepare,
	})
	if err != nil {
		t.Fatal(err)
	}
	turns, err := workspaceagent.New(local)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(memory)
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetConversationWorkspace(hub); err != nil {
		t.Fatal(err)
	}
	if err := app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	f.handler = taskruntime.New(taskruntime.Services{
		Chat: app,
		BrowserSession: func(context.Context, *http.Request) (identity.Principal, bool) {
			return f.owner, true
		},
	})
	var detail workspaceagent.ConversationDetail
	f.request(http.MethodPost, "send", map[string]any{
		"workspaceId": "workspace", "runtimeId": "pi", "text": "run with my official Key",
		"modelRef": map[string]string{"gatewayId": gatewayID, "model": modelID},
	}, http.StatusAccepted, &detail)
	finished := waitSkyBotHistory(t, f, detail.Conversation.ID, "fixture execution completed:", 1)
	turn := finished.Turns[0]
	if turn.Model.GatewayID != gatewayID || turn.Model.CredentialRevision != saved.Revision || turn.Model.ModelID != modelID {
		t.Fatal("the native Turn did not retain the frozen personal model reference")
	}
	select {
	case call := <-observed:
		if call.turnID != turn.ID || call.model.ModelID != modelID || call.model.Protocol != "openai-chat-completions" ||
			call.model.BaseURL != "https://api.deepseek.com/v1" || call.model.APIKey != key {
			t.Fatal("native Runner call did not carry the personal model and credential")
		}
	default:
		t.Fatal("native Runner call did not resolve a model")
	}
}

type officialRunnerMemory struct{ dualEndPersonalMemory }

func (m officialRunnerMemory) GetSnapshot(ctx context.Context, principal identity.Principal, _ string) (personalmemory.Snapshot, error) {
	return m.CreateSnapshot(ctx, principal, personalmemory.CreateSnapshotRequest{})
}

type officialRunnerModelCall struct {
	turnID string
	model  native.Model
}

type observeOfficialRunnerModel struct {
	observed chan<- officialRunnerModelCall
}

func (o observeOfficialRunnerModel) Open(ctx context.Context, workspace, conversation, turn string, model native.Model) (native.Model, func(), error) {
	select {
	case o.observed <- officialRunnerModelCall{turnID: turn, model: model}:
	default:
	}
	return (sessionmodel.Direct{}).Open(ctx, workspace, conversation, turn, model)
}
