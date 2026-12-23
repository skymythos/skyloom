package application

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	conversations "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSkyBotPersonalChatCanonicalHistoryAndSwitchBackToMaaS(t *testing.T) {
	fixture, store, device := skyBotChatE2E(t)
	const firstPrompt = "canonical history before subscription"
	const personalReply = "PERSONAL_RUNNER_CANONICAL_REPLY"
	var detail workspaceagent.ConversationDetail
	fixture.request(http.MethodPost, "send", map[string]any{
		"workspaceId": "workspace", "runtimeId": "pi", "text": firstPrompt,
	}, http.StatusAccepted, &detail)
	id := detail.Conversation.ID
	if id == "" {
		t.Fatal("normal Chat did not return a conversation ID")
	}
	waitSkyBotHistory(t, fixture, id, "fixture execution completed:", 1)
	fixture.request(http.MethodPost, "send", map[string]any{
		"workspaceId": "workspace", "conversationId": id, "runtimeId": "pi", "text": "personal request",
		"modelSource": skybotpersonalSource, "modelRef": map[string]string{"model": "gpt-fixture-subscription"},
	}, http.StatusAccepted, &detail)
	job := waitSkyBotDeviceClaim(t, store, device.Token)
	if job.Usage != skybotpersonal.UsageChat || job.Runtime != skybotpersonal.RuntimePi ||
		job.Model != "gpt-fixture-subscription" || !strings.Contains(job.Prompt, firstPrompt) {
		t.Fatalf("wrong device binding or missing conversation history: %+v", job)
	}
	if err := store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Reply: personalReply}); err != nil {
		t.Fatal(err)
	}
	waitSkyBotHistory(t, fixture, id, personalReply, 2)
	fixture.request(http.MethodPost, "send", map[string]any{
		"workspaceId": "workspace", "conversationId": id, "runtimeId": "pi", "text": "switch back explicitly",
		"modelSource": "maas", "modelRef": map[string]string{"gatewayId": "gateway-fixture", "model": "fixture"},
	}, http.StatusAccepted, &detail)
	finished := waitSkyBotHistory(t, fixture, id, "fixture execution completed:", 3)
	for _, msg := range finished.Messages {
		if msg.Text == personalReply && msg.ConversationID == id && msg.Role == "assistant" {
			if next, err := store.Claim(t.Context(), device.Token); err != nil || next != nil {
				t.Fatalf("MaaS unexpectedly queued personal inference: %+v %v", next, err)
			}
			return
		}
	}
	t.Fatal("switching back lost the subscription reply in canonical history")
}

func TestSkyBotPersonalChatCanonicalProjectMainInput(t *testing.T) {
	fixture, store, device := skyBotChatE2E(t)
	var project conversations.Project
	fixture.request(http.MethodPost, "projects/create", map[string]string{
		"workspaceId": "workspace", "name": "Personal runner project", "kind": "project",
	}, http.StatusOK, &project)
	var detail workspaceagent.ConversationDetail
	fixture.request(http.MethodPost, "conversation-prepare", map[string]string{
		"workspaceId": "workspace", "projectId": project.ID,
	}, http.StatusOK, &detail)
	id := detail.Conversation.ID
	fixture.request(http.MethodPost, "project-main-bind", map[string]string{
		"workspaceId": "workspace", "projectId": project.ID, "conversationId": id,
	}, http.StatusOK, nil)
	fixture.request(http.MethodPost, "main-input-send", map[string]any{
		"workspaceId": "workspace", "conversationId": id, "projectId": project.ID, "projectRole": "main",
		"text": "only this project main conversation", "runtimeId": "pi",
		"modelSource": skybotpersonalSource, "modelRef": map[string]string{"model": "gpt-fixture-subscription"},
	}, http.StatusAccepted, &detail)
	job := waitSkyBotDeviceClaim(t, store, device.Token)
	fixture.request(http.MethodPost, "main-input-send", map[string]any{
		"workspaceId": "workspace", "conversationId": id, "projectId": project.ID, "projectRole": "main",
		"text": "attempt to change the active source", "runtimeId": "pi",
		"modelSource": "maas", "modelRef": map[string]string{"gatewayId": "gateway-fixture", "model": "fixture"},
	}, http.StatusConflict, nil)
	const reply = "PERSONAL_PROJECT_MAIN_REPLY"
	if err := store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Reply: reply}); err != nil {
		t.Fatal(err)
	}
	if saved := waitSkyBotHistory(t, fixture, id, reply, 1); saved.Conversation.ProjectID != project.ID {
		t.Fatalf("project main turn was attached to another project: %s", saved.Conversation.ProjectID)
	}
}

func skyBotChatE2E(t *testing.T) (*projectThreadRunnerFixture, *skybotpersonal.Store, skybotpersonal.Device) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := skybotpersonal.NewStore(pool)
	if err := store.Migrate(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	fixture := newProjectThreadRunnerFixture(t)
	if err := fixture.local.SetPersonalChat(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	fixture.handler = taskruntime.New(taskruntime.Services{
		Chat: fixture.app, PersonalRunnerBrowser: func(*http.Request) (identity.Principal, bool) {
			return fixture.owner, true
		},
	})
	return fixture, store, authorizeSkyBotTestDevice(t, store, fixture.owner.SubjectID)
}

const skybotpersonalSource = "subscription"

func authorizeSkyBotTestDevice(t *testing.T, store *skybotpersonal.Store, owner string) skybotpersonal.Device {
	t.Helper()
	pairing, err := store.CreatePairing(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	device, err := store.Pair(t.Context(), pairing.Code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Claim(t.Context(), device.Token); err != nil {
		t.Fatal(err)
	}
	authorization, err := store.RequestConnection(t.Context(), owner, skybotpersonal.KindConnect)
	if err != nil {
		t.Fatal(err)
	}
	if claimed := waitSkyBotDeviceClaim(t, store, device.Token); claimed.ID != authorization.ID {
		t.Fatalf("wrong connection job: %+v", claimed)
	}
	result := skybotpersonal.Completion{OK: true, Connected: true, Models: []skybotpersonal.Model{
		{ID: "gpt-fixture-subscription", DisplayName: "Fixture Subscription", Runtimes: []string{skybotpersonal.RuntimePi, skybotpersonal.RuntimeCodex}},
	}}
	if err = store.Complete(t.Context(), device.Token, authorization.ID, result); err != nil {
		t.Fatal(err)
	}
	return device
}

func waitSkyBotDeviceClaim(t *testing.T, store *skybotpersonal.Store, token string) *skybotpersonal.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := store.Claim(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if job != nil {
			return job
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("personal Runner did not receive a job")
		}
	}
}

func waitSkyBotHistory(t *testing.T, f *projectThreadRunnerFixture, id, reply string, turnCount int) workspaceagent.ConversationDetail {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var detail workspaceagent.ConversationDetail
		f.request(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+id, nil, http.StatusOK, &detail)
		if detail.Conversation.ID == id && len(detail.Turns) == turnCount {
			turn := detail.Turns[turnCount-1]
			for _, msg := range detail.Messages {
				if turn.Status == workspaceagent.TurnSucceeded && msg.Role == "assistant" && msg.TurnID == turn.ID && strings.Contains(msg.Text, reply) {
					return detail
				}
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("canonical Chat did not contain %q in turn %d: %+v", reply, turnCount, detail.Turns)
		}
	}
}
