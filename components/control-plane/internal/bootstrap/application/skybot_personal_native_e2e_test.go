package application

import (
	"net/http"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
)

func TestSkyBotPersonalNativeCanonicalChatAndExplicitMaaSSwitch(t *testing.T) {
	for _, runtime := range []string{"claude", "qwen", "deepseek"} {
		t.Run(runtime, func(t *testing.T) { verifyPersonalNativeCanonical(t, runtime) })
	}
}

func verifyPersonalNativeCanonical(t *testing.T, runtime string) {
	t.Helper()
	fixture, store, device := skyBotChatE2E(t)
	resourceID := runtime + "-subscription"
	modelID := resource.NativeModelID(resourceID, "same-model")
	refresh, err := store.RequestConnection(t.Context(), fixture.owner.SubjectID, skybotpersonal.KindRefresh)
	if err != nil {
		t.Fatal(err)
	}
	if job := waitSkyBotDeviceClaim(t, store, device.Token); job.ID != refresh.ID {
		t.Fatal("wrong refresh job")
	}
	projection := skybotpersonal.Completion{OK: true, Connected: true, Models: []skybotpersonal.Model{{ID: modelID, DisplayName: "same-model", Runtimes: []string{runtime}, ResourceID: resourceID}}, Resources: []resource.Resource{{ID: resourceID, Provider: runtime, AuthMode: "subscription", State: "configured", Usage: resource.Usage{State: "unknown"}}}}
	if err := store.Complete(t.Context(), device.Token, refresh.ID, projection); err != nil {
		t.Fatal(err)
	}
	var detail workspaceagent.ConversationDetail
	fixture.request(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "runtimeId": runtime, "text": "native personal request", "modelSource": skybotpersonalSource, "modelRef": map[string]string{"model": modelID}}, http.StatusAccepted, &detail)
	job := waitSkyBotDeviceClaim(t, store, device.Token)
	if job.Runtime != runtime || job.Model != modelID || job.Usage != skybotpersonal.UsageChat {
		t.Fatalf("wrong native route: %+v", job)
	}
	if err := store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Reply: "NATIVE_PERSONAL_REPLY"}); err != nil {
		t.Fatal(err)
	}
	finished := waitSkyBotHistory(t, fixture, detail.Conversation.ID, "NATIVE_PERSONAL_REPLY", 1)
	if finished.Conversation.RuntimeID != "pi" || finished.Turns[0].Model.ProviderID != runtime {
		t.Fatalf("canonical identity: %+v %+v", finished.Conversation, finished.Turns[0].Model)
	}
	fixture.request(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "conversationId": detail.Conversation.ID, "runtimeId": "pi", "text": "explicit platform turn", "modelSource": "maas", "modelRef": map[string]string{"gatewayId": "gateway-fixture", "model": "fixture"}}, http.StatusAccepted, &detail)
	waitSkyBotHistory(t, fixture, detail.Conversation.ID, "fixture execution completed:", 2)
	if extra, err := store.Claim(t.Context(), device.Token); err != nil || extra != nil {
		t.Fatalf("platform turn used personal resource: %+v %v", extra, err)
	}
}
