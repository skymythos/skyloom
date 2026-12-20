package workspaceagent_test

import (
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestPersonalChatOnlyAcceptsVerifiedPrivateBrowserText(t *testing.T) {
	p := identity.Principal{SubjectID: "owner"}
	input := workspaceagent.SubmitTurnRequest{ModelSource: workspaceagent.PersonalChatModelSource, ModelRef: &workspaceagent.ModelRef{Model: "gpt-plan"}}
	if err := workspaceagent.ValidatePersonalChat(t.Context(), p, &input); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("internal delegation gained browser admission: %v", err)
	}
	input.VerifyPersonalChatBrowser(p.SubjectID)
	if err := workspaceagent.ValidatePersonalChat(t.Context(), p, &input); err != nil || input.RuntimeID != "pi" {
		t.Fatalf("browser admission failed to bind Pi: %v, %+v", err, input)
	}
	input.ReferencedMessageID = "bound-to-reference"
	if err := workspaceagent.ValidatePersonalChat(t.Context(), p, &input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unsupported reference was accepted: %v", err)
	}
}

func TestPersonalTurnDoesNotReplaceMaaSProtocolOrHideCanonicalTranscript(t *testing.T) {
	started := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	subscribed := started.Add(time.Minute)
	reset := subscribed.Add(time.Minute)
	maas := workspaceagent.ModelLock{GatewayID: "maas", LogicalModel: "pi-compatible", Protocol: modelconfig.ModelProtocolAnthropicMessages}
	turns := []workspaceagent.Turn{{Model: maas, Status: workspaceagent.TurnSucceeded, CompletedAt: &started},
		{Model: workspaceagent.PersonalChatModel("gpt-plan"), Status: workspaceagent.TurnSucceeded, CompletedAt: &subscribed}}
	if last := workspaceagent.LastNativeChatModel(turns); !last.Equal(maas) {
		t.Fatalf("native protocol lost: %+v", last)
	}
	if boundary := workspaceagent.NativeResumeBoundary(workspaceagent.Conversation{}, turns); boundary == nil || !boundary.Equal(subscribed) {
		t.Fatalf("resume should reload canonical history: %v", boundary)
	}
	if boundary := workspaceagent.NativeResumeBoundary(workspaceagent.Conversation{ContextStartAt: &reset}, turns); boundary == nil || !boundary.Equal(reset) {
		t.Fatalf("clear-context boundary went backward: %v", boundary)
	}
}
