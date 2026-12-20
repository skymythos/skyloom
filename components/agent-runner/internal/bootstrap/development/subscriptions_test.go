package development

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsubscription"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	conversations "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type subscriptionProbe struct {
	profiles []string
}

func (p *subscriptionProbe) Status(_ context.Context, owner string) (native.SubscriptionStatus, error) {
	p.profiles = append(p.profiles, owner)
	return native.SubscriptionStatus{Provider: "qwen", State: "signed_out"}, nil
}

func (p *subscriptionProbe) Start(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}

func (p *subscriptionProbe) Cancel(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}

func (p *subscriptionProbe) Logout(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}

func (p *subscriptionProbe) Environment(_ context.Context, owner, _, _ string) ([]string, error) {
	p.profiles = append(p.profiles, owner)
	return []string{"QWEN_HOME=/private/qwen"}, nil
}

func TestSandboxSubscriptionUsesOwnersProfileAndFencesLogout(t *testing.T) {
	t.Parallel()
	probe := &subscriptionProbe{}
	subscriptions := &sandboxSubscriptions{
		owner: "owner", generation: 8, qwen: probe, activity: runtimeactivity.New(),
		binding: func(_ context.Context, _, conversation string) (conversations.Conversation, error) {
			result := conversations.Conversation{Type: "agent_session", RuntimeID: "qwen", UserID: "owner"}
			switch conversation {
			case "project-chat":
				result.ProjectID = "project"
			case "thread-chat":
				result.ProjectID = "project"
				result.ThreadID = "thread-1"
			case "local-chat":
				result.MachineID = "machine-a"
			}
			return result, nil
		},
	}
	call := func(user, generation, workspace, action string) *httptest.ResponseRecorder {
		body, err := json.Marshal(native.SubscriptionRequest{WorkspaceID: workspace, Provider: "qwen", Action: action})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, native.SubscriptionPath, bytes.NewReader(body))
		request.Header.Set("X-Forwarded-User", user)
		request.Header.Set("X-Fusion-Runtime-Generation", generation)
		recorder := httptest.NewRecorder()
		subscriptions.ServeHTTP(recorder, request)
		return recorder
	}
	if call("other", "8", "workspace-a", "status").Code != http.StatusForbidden ||
		call("owner", "7", "workspace-a", "status").Code != http.StatusForbidden ||
		call("owner", "8", "../path", "status").Code != http.StatusBadRequest {
		t.Fatal("invalid owner, generation or workspace reached the subscription client")
	}
	first := call("owner", "8", "workspace-a", "status")
	second := call("owner", "8", "workspace-b", "status")
	if first.Code != http.StatusOK || second.Code != http.StatusOK || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("owner subscription status unavailable")
	}
	if _, _, err := subscriptions.environment(t.Context(), native.RunRequest{RuntimeID: "qwen", ConversationID: "thread-chat"}); err == nil {
		t.Fatal("sub-thread obtained the subscription profile")
	}
	if _, _, err := subscriptions.environment(t.Context(), native.RunRequest{RuntimeID: "qwen", ConversationID: "local-chat"}); err == nil {
		t.Fatal("local machine chat obtained the subscription profile")
	}
	_, releaseProject, err := subscriptions.environment(t.Context(), native.RunRequest{RuntimeID: "qwen", ConversationID: "project-chat", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatalf("owner personal project rejected: %v", err)
	}
	releaseProject()
	_, release, err := subscriptions.environment(t.Context(), native.RunRequest{RuntimeID: "qwen", ConversationID: "personal-chat", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	busy := call("owner", "8", "workspace-b", "logout")
	release()
	if busy.Code != http.StatusConflict || call("owner", "8", "workspace-b", "logout").Code != http.StatusOK {
		t.Fatal("logout must wait for the account's active Chat")
	}
	if !slices.Equal(probe.profiles, []string{"owner", "owner", "owner", "owner", "owner"}) {
		t.Fatalf("workspaces did not use one owner profile: %v", probe.profiles)
	}
}

type openAISubscriptionProbe struct {
	completed string
	released  int
}

func (p *openAISubscriptionProbe) Status(_ context.Context, _ string) (native.SubscriptionStatus, error) {
	return native.SubscriptionStatus{
		Provider: "openai", State: "connected", Revision: "rev-1",
		Models: []native.SubscriptionModel{{ID: "gpt-6.1-sol", DisplayName: "GPT 6.1 Sol"}},
	}, nil
}
func (p *openAISubscriptionProbe) Start(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}
func (p *openAISubscriptionProbe) Cancel(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}
func (p *openAISubscriptionProbe) Logout(ctx context.Context, owner string) (native.SubscriptionStatus, error) {
	return p.Status(ctx, owner)
}
func (p *openAISubscriptionProbe) Complete(ctx context.Context, _, cb string) (native.SubscriptionStatus, error) {
	if cb == "bad" {
		return native.SubscriptionStatus{Provider: "openai", State: "pending"}, sandboxsubscription.ErrInvalidCallback
	}
	p.completed = cb
	return p.Status(ctx, "")
}
func (p *openAISubscriptionProbe) IssueSessionRoute(_ context.Context, _, _, _ string) (string, string, func(), error) {
	return "http://127.0.0.1:4444/v1", "turn-tok", func() { p.released++ }, nil
}

func TestSandboxSubscriptionOpenAICallbackAndRouteLease(t *testing.T) {
	probe := &openAISubscriptionProbe{}
	subscriptions := &sandboxSubscriptions{
		owner: "owner", generation: 8, codex: probe, activity: runtimeactivity.New(),
		binding: func(_ context.Context, _, _ string) (conversations.Conversation, error) {
			return conversations.Conversation{Type: "agent_session", RuntimeID: "pi", UserID: "owner"}, nil
		},
	}
	send := func(action, callback string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(native.SubscriptionRequest{WorkspaceID: "ws-1", Provider: "openai", Action: action, CallbackURL: callback})
		req := httptest.NewRequest(http.MethodPost, native.SubscriptionPath, bytes.NewReader(body))
		req.Header.Set("X-Forwarded-User", "owner")
		req.Header.Set("X-Fusion-Runtime-Generation", "8")
		rec := httptest.NewRecorder()
		subscriptions.ServeHTTP(rec, req)
		return rec
	}
	if send("status", "http://127.0.0.1:1455/auth/callback?code=c&state=s").Code != http.StatusBadRequest {
		t.Fatal("callbackUrl accepted on non-callback action")
	}
	if send("callback", "bad").Code != http.StatusBadRequest {
		t.Fatal("invalid callback did not return 400")
	}
	okResp := send("callback", "http://127.0.0.1:1455/auth/callback?code=c&state=s")
	if okResp.Code != http.StatusOK || probe.completed == "" {
		t.Fatalf("valid callback failed: %d", okResp.Code)
	}
	baseURL, key, release, err := subscriptions.modelRoute(t.Context(), native.RunRequest{
		RuntimeID: "pi", WorkspaceID: "ws-1", ConversationID: "conv-1",
		Model: native.Model{ProviderID: "openai", Protocol: "openai-responses", ModelID: "gpt-6.1-sol", SubscriptionRevision: "rev-1"},
	})
	if err != nil || baseURL != "http://127.0.0.1:4444/v1" || key != "turn-tok" {
		t.Fatalf("modelRoute failed: %q %q %v", baseURL, key, err)
	}
	if send("logout", "").Code != http.StatusConflict {
		t.Fatal("logout allowed while OpenAI subscription turn active")
	}
	release()
	if probe.released != 1 || send("logout", "").Code != http.StatusOK {
		t.Fatal("logout failed after releasing OpenAI route lease")
	}
}
