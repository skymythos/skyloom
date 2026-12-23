package development

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsubscription"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	conversations "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type nativeSubscriptionClient interface {
	Status(context.Context, string) (agentbotv1.SubscriptionStatus, error)
	Start(context.Context, string) (agentbotv1.SubscriptionStatus, error)
	Cancel(context.Context, string) (agentbotv1.SubscriptionStatus, error)
	Logout(context.Context, string) (agentbotv1.SubscriptionStatus, error)
}

type callbackSubscriptionClient interface {
	nativeSubscriptionClient
	Complete(context.Context, string, string) (agentbotv1.SubscriptionStatus, error)
}

type openAISubscriptionClient interface {
	callbackSubscriptionClient
	IssueSessionRoute(context.Context, string, string, string) (string, string, func(), error)
}

type subscriptionClient interface {
	nativeSubscriptionClient
	Environment(context.Context, string, string, string) ([]string, error)
}

type sandboxSubscriptions struct {
	owner      string
	generation uint64
	qwen       subscriptionClient
	claude     callbackSubscriptionClient
	codex      openAISubscriptionClient
	agy        callbackSubscriptionClient
	binding    func(context.Context, string, string) (conversations.Conversation, error)
	activity   *runtimeactivity.Tracker
	// The Sandbox belongs to one user. Workspaces authorize requests to that
	// account and do not create separate provider profiles.
	profileMu sync.RWMutex
}

var subscriptionWorkspaceID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,200}$`)

func isSandboxSubscriptionOwner(r *http.Request, owner string, generation uint64) bool {
	forwardedGeneration, err := strconv.ParseUint(r.Header.Get("X-Fusion-Runtime-Generation"), 10, 64)
	return err == nil && generation != 0 && forwardedGeneration == generation && owner != "" &&
		r.Header.Get("X-Forwarded-User") == owner && r.Header.Get("X-Fusion-Group-Id") == ""
}

// ServeHTTP handles trusted Control Plane actions for the owner and generation.
func (s *sandboxSubscriptions) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isSandboxSubscriptionOwner(r, s.owner, s.generation) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	input, valid := readSandboxSubscription(w, r)
	if !valid {
		http.Error(w, "invalid subscription request", http.StatusBadRequest)
		return
	}
	action := s.resolveAction(input)
	if action == nil {
		http.Error(w, "invalid subscription action", http.StatusBadRequest)
		return
	}
	if input.Action != "status" {
		if input.Provider == agentbotv1.QwenSubscriptionProvider ||
			input.Provider == agentbotv1.OpenAISubscriptionProvider ||
			input.Provider == agentbotv1.AGYSubscriptionProvider {
			if !s.profileMu.TryLock() {
				http.Error(w, "subscription is in use", http.StatusConflict)
				return
			}
			defer s.profileMu.Unlock()
		}
		defer s.activity.Begin()()
	}
	result, err := action(r.Context(), s.owner)
	if errors.Is(err, sandboxsubscription.ErrInvalidCallback) {
		http.Error(w, "invalid subscription callback", http.StatusBadRequest)
		return
	}
	if err != nil || result.Provider != input.Provider || result.Validate() != nil {
		http.Error(w, "subscription state unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func readSandboxSubscription(w http.ResponseWriter, r *http.Request) (agentbotv1.SubscriptionRequest, bool) {
	var input agentbotv1.SubscriptionRequest
	reader := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	reader.DisallowUnknownFields()
	valid := reader.Decode(&input) == nil && reader.Decode(new(any)) == io.EOF &&
		subscriptionWorkspaceID.MatchString(input.WorkspaceID)
	return input, valid
}

func (s *sandboxSubscriptions) resolveAction(input agentbotv1.SubscriptionRequest) func(context.Context, string) (agentbotv1.SubscriptionStatus, error) {
	client := s.providerClient(input.Provider)
	if client == nil {
		return nil
	}
	if input.Action == "callback" {
		cb, ok := client.(callbackSubscriptionClient)
		if !ok || input.CallbackURL == "" {
			return nil
		}
		return func(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
			return cb.Complete(ctx, owner, input.CallbackURL)
		}
	}
	if input.CallbackURL != "" {
		return nil
	}
	switch input.Action {
	case "status":
		return client.Status
	case "start":
		return client.Start
	case "cancel":
		return client.Cancel
	case "logout":
		return client.Logout
	default:
		return nil
	}
}

func (s *sandboxSubscriptions) providerClient(provider string) nativeSubscriptionClient {
	switch provider {
	case agentbotv1.OpenAISubscriptionProvider:
		return s.codex
	case agentbotv1.ClaudeSubscriptionProvider:
		return s.claude
	case agentbotv1.AGYSubscriptionProvider:
		return s.agy
	case agentbotv1.QwenSubscriptionProvider:
		return s.qwen
	default:
		return nil
	}
}

func (s *sandboxSubscriptions) environment(ctx context.Context, input agentbotv1.RunRequest) ([]string, func(), error) {
	binding, err := s.binding(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return nil, nil, err
	}
	if !s.personalBinding(binding, input.RuntimeID) {
		return nil, nil, errors.New("subscription is only available to the Sandbox owner's personal Chat")
	}
	// Hold the account until the native process exits, including across a
	// concurrent attempt to log out from another Workspace.
	if !s.profileMu.TryRLock() {
		return nil, nil, errors.New("subscription login is changing")
	}
	env, err := s.qwen.Environment(ctx, s.owner, input.Model.SubscriptionRevision, input.Model.ModelID)
	if err != nil {
		s.profileMu.RUnlock()
		return nil, nil, err
	}
	return env, s.profileMu.RUnlock, nil
}

func (s *sandboxSubscriptions) modelRoute(ctx context.Context, input agentbotv1.RunRequest) (string, string, func(), error) {
	if s.codex == nil || input.Model.ProviderID != agentbotv1.OpenAISubscriptionProvider {
		return "", "", nil, errors.New("OpenAI subscription is unavailable")
	}
	binding, err := s.binding(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return "", "", nil, err
	}
	if !s.personalBinding(binding, input.RuntimeID) {
		return "", "", nil, errors.New("subscription is only available to the Sandbox owner's personal Chat")
	}
	if !s.profileMu.TryRLock() {
		return "", "", nil, errors.New("subscription login is changing")
	}
	baseURL, apiKey, release, err := s.codex.IssueSessionRoute(ctx, s.owner, input.Model.SubscriptionRevision, input.Model.ModelID)
	if err != nil {
		s.profileMu.RUnlock()
		return "", "", nil, err
	}
	return baseURL, apiKey, func() {
		release()
		s.profileMu.RUnlock()
	}, nil
}

// personalBinding 允许本人云端个人对话与个人项目主会话使用个人订阅，但拒绝子线程、群聊与本地机器。
func (s *sandboxSubscriptions) personalBinding(binding conversations.Conversation, runtimeID string) bool {
	if binding.UserID != s.owner || binding.RuntimeID != runtimeID || binding.Type != "agent_session" {
		return false
	}
	if binding.ThreadID != "" || binding.ParentConversationID != "" || binding.MachineID != "" {
		return false
	}
	return binding.AgentBotID == "" || binding.AgentBotID == "assistant"
}
