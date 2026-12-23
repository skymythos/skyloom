package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	model "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"testing"
)

func TestThinkingConfigurationUsesSelectedMachineWithoutPersonalGateway(t *testing.T) {
	w := &configurationWorkspace{}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Workspace: w})
	ctx := executionenvironment.WithMachine(t.Context(), "machine-a")
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	q := workspaceagent.NativeConfigurationRequest{WorkspaceID: "ws", ProjectID: "project", RuntimeID: "pi"}
	result, err := a.ReadNativeConfiguration(ctx, p, q)
	if err != nil || result.Thinking == nil || w.request.ProjectID != "project" || !w.request.Model.IsZero() || w.request.ConversationID != "" || w.request.RequestID == "" {
		t.Fatal(result, err, w.request)
	}
	q.ModelRef = workspaceagent.ModelRef{GatewayID: "platform", Model: "coding"}
	if _, err = a.ReadNativeConfiguration(ctx, p, q); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal("mixed machine model accepted", err)
	}
}

type configurationWorkspace struct {
	fakeConversationWorkspace
	request   native.ConfigurationRequest
	principal iam.Principal
}

func (w *configurationWorkspace) ReadAgentSessionConfiguration(ctx context.Context, p iam.Principal, q native.ConfigurationRequest) (*native.SessionConfiguration, error) {
	w.request = q
	w.principal = p
	return &native.SessionConfiguration{Thinking: &native.ThinkingConfiguration{ConfigID: "native", DefaultValue: "medium"}}, nil
}

func TestThinkingConfigurationUsesOwnedConversationAndSelectedPersonalModel(t *testing.T) {
	r := chattest.NewMemoryRepository()
	r.Conversations["owned"] = workspaceagent.Conversation{ID: "owned", WorkspaceID: "ws", UserID: "owner", Type: workspaceagent.ConversationTypeAgentSession}
	r.Conversations["assistant"] = workspaceagent.Conversation{ID: "assistant", WorkspaceID: "ws", UserID: "owner", Type: workspaceagent.ConversationTypeAssistantChat}
	turns, _ := workspaceagent.New(r)
	models := &selectableApplicationModels{workerModelResolver: workerModelResolver{model: model.FrozenModel{APIKey: "owner-secret", Model: "coding-id", Protocol: model.ModelProtocolOpenAIResponses}}}
	w := &configurationWorkspace{}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns, Models: models, Workspace: w})
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	q := workspaceagent.NativeConfigurationRequest{WorkspaceID: "ws", ConversationID: "owned", RuntimeID: "codex", ModelRef: workspaceagent.ModelRef{GatewayID: "g", Model: "coding"}}
	result, err := a.ReadNativeConfiguration(t.Context(), p, q)
	if err != nil || result.Thinking == nil || w.request.Model.APIKey != "owner-secret" || w.request.ConversationID != "owned" || len(models.selected) != 1 {
		t.Fatal(result, err, w.request)
	}
	q.ConversationID = ""
	if _, err = a.ReadNativeConfiguration(t.Context(), p, q); err != nil || w.request.ConversationID == "" || w.request.RequestID == "" {
		t.Fatal("unbound probe failed", err)
	}
	for _, id := range []string{"assistant", "foreign"} {
		q.ConversationID = id
		if _, err = a.ReadNativeConfiguration(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatal("foreign or assistant configuration accepted:", err)
		}
	}
	q.WorkspaceID = "other"
	if _, err = a.ReadNativeConfiguration(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
	q.WorkspaceID = "ws"
	q.RuntimeID = "gemini"
	if _, err = a.ReadNativeConfiguration(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal("uninstalled CLI accepted", err)
	}
}
