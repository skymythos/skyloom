package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
)

func TestPersonalNativeChatFreezesActualRuntimeWithoutChangingMaaSContainer(t *testing.T) {
	p := identity.Principal{SubjectID: "owner"}
	for _, runtime := range []string{"claude", "qwen", "deepseek"} {
		modelID := resource.NativeModelID(runtime+"-subscription", "same-model")
		q := workspaceagent.SubmitTurnRequest{ModelSource: workspaceagent.PersonalChatModelSource, ModelRef: &workspaceagent.ModelRef{Model: modelID}, RuntimeID: runtime}
		q.VerifyPersonalChatBrowser(p.SubjectID)
		if err := workspaceagent.ValidatePersonalChat(t.Context(), p, &q); err != nil || q.RuntimeID != "pi" {
			t.Fatalf("%s container: %+v %v", runtime, q, err)
		}
		model := workspaceagent.PersonalChatModel(modelID)
		if model.ProviderID != runtime || workspaceagent.PersonalModelRuntime(model.ModelID) != runtime {
			t.Fatalf("lost personal runtime: %+v", model)
		}
		q.RuntimeID = "codex"
		if err := workspaceagent.ValidatePersonalChat(t.Context(), p, &q); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("mismatched %s: %v", runtime, err)
		}
	}
}
