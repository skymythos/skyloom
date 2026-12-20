package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type predictionRepo struct {
	workspaceagent.Repository
	mu     sync.Mutex
	detail workspaceagent.ConversationDetail
}

func (r *predictionRepo) GetConversation(_ context.Context, user, workspace, id string) (workspaceagent.ConversationDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if user != "u" || workspace != "w" || id != "c" {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
	d := r.detail
	d.Turns = append([]workspaceagent.Turn(nil), d.Turns...)
	d.Messages = append([]workspaceagent.Message(nil), d.Messages...)
	return d, nil
}
func (r *predictionRepo) change(f func(*workspaceagent.ConversationDetail)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(&r.detail)
}

type predictionRuntime struct {
	request chan agentruntime.RuntimeRequest
	release chan struct{}
}

func (r *predictionRuntime) Run(ctx context.Context, q agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.request <- q
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return agentruntime.RuntimeResult{}, ctx.Err()
		}
	}
	return agentruntime.RuntimeResult{Text: "继续分析", Usage: agentruntime.Usage{InputTokens: 10, OutputTokens: 3, ModelCalls: 1}}, nil
}
func predictionFixture(t *testing.T) (*workspaceagent.Application, *predictionRepo, *predictionRuntime, identity.Principal, workspaceagent.ComposerPredictionRequest) {
	t.Helper()
	repo := &predictionRepo{Repository: chattest.NewMemoryRepository(), detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", UserID: "u", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "t", MessageID: "m", Status: workspaceagent.TurnSucceeded, Revision: 2}}, Messages: []workspaceagent.Message{{ID: "m", Role: "user", Text: "分析"}, {ID: "a", TurnID: "t", Role: "assistant", Text: "已分析"}}}}
	svc, _ := workspaceagent.New(repo)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: svc, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "model", APIKey: "secret", BaseURL: "https://invalid", Capabilities: modelv1.Capabilities{MaxOutputTokens: 8192}}}})
	runtime := &predictionRuntime{request: make(chan agentruntime.RuntimeRequest, 10)}
	if err := app.SetComposerPredictions(workspaceagent.ComposerPredictionConfig{Runtime: runtime}); err != nil {
		t.Fatal(err)
	}
	return app, repo, runtime, identity.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}, workspaceagent.ComposerPredictionRequest{WorkspaceID: "w", ConversationID: "c", TurnID: "t", Revision: 2}
}
func TestPredictionUsesAuthorizedHistoryAndCachesWithoutUsage(t *testing.T) {
	app, _, runtime, p, q := predictionFixture(t)
	got, err := app.PredictComposer(t.Context(), p, q)
	if err != nil || got.Text != "继续分析" || got.Usage.ModelCalls != 1 {
		t.Fatalf("result=%+v err=%v", got, err)
	}
	call := <-runtime.request
	if call.OutputTokenLimit != 0 || call.MaxOutputTokens != 8192 || call.Budget.MaxModelCalls != 1 || call.Budget.Timeout != 30*time.Second || len(call.AdditionalTools) != 0 || len(call.ToolDefinitions) != 0 || len(call.History) != 2 || call.APIKey != "secret" {
		t.Fatalf("request=%+v", call)
	}
	got, err = app.PredictComposer(t.Context(), p, q)
	if err != nil || got.Text != "继续分析" || got.Usage.ModelCalls != 0 || len(runtime.request) != 0 {
		t.Fatalf("cached=%+v err=%v", got, err)
	}
	_, err = app.PredictComposer(t.Context(), identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"w"}}, q)
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unauthorized err=%v", err)
	}
}
func TestPredictionRejectsObsoleteAndPendingStates(t *testing.T) {
	cases := map[string]func(*workspaceagent.ConversationDetail){
		"revision": func(d *workspaceagent.ConversationDetail) { d.Turns[0].Revision++ },
		"failed":   func(d *workspaceagent.ConversationDetail) { d.Turns[0].Status = workspaceagent.TurnFailed },
		"canceled": func(d *workspaceagent.ConversationDetail) { d.Turns[0].Status = workspaceagent.TurnCanceled },
		"queued": func(d *workspaceagent.ConversationDetail) {
			d.Turns = append(d.Turns, workspaceagent.Turn{ID: "next", Status: workspaceagent.TurnQueued})
		},
		"running": func(d *workspaceagent.ConversationDetail) { d.Conversation.RunningTurnCount = 1 },
		"input": func(d *workspaceagent.ConversationDetail) {
			d.Messages = append(d.Messages, workspaceagent.Message{MainInput: &api.MainInputReceipt{State: api.MainInputUnknown}})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			app, repo, runtime, p, q := predictionFixture(t)
			repo.change(mutate)
			got, err := app.PredictComposer(t.Context(), p, q)
			if err != nil || got.Text != "" || len(runtime.request) != 0 {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
}
func TestPredictionDiscardsLateResultAndRejectsDuplicate(t *testing.T) {
	app, repo, runtime, p, q := predictionFixture(t)
	runtime.release = make(chan struct{})
	done := make(chan workspaceagent.ComposerPredictionResult, 1)
	go func() { value, _ := app.PredictComposer(context.Background(), p, q); done <- value }()
	<-runtime.request
	if _, err := app.PredictComposer(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrSidecarCapacity) {
		t.Fatalf("duplicate=%v", err)
	}
	repo.change(func(d *workspaceagent.ConversationDetail) {
		d.Turns = append(d.Turns, workspaceagent.Turn{ID: "new", Status: workspaceagent.TurnQueued})
	})
	close(runtime.release)
	if got := <-done; got.Text != "" || got.Usage.ModelCalls != 1 {
		t.Fatalf("late=%+v", got)
	}
}
func TestPredictionCancellationReleasesCapacity(t *testing.T) {
	app, _, runtime, p, q := predictionFixture(t)
	runtime.release = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := app.PredictComposer(ctx, p, q); done <- err }()
	<-runtime.request
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(runtime.release)
	if _, err := app.PredictComposer(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
}
func TestPredictionHistoryFiltersAndBounds(t *testing.T) {
	now := time.Now()
	earlier := now.Add(-time.Minute)
	d := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ContextStartAt: &now}, Turns: []workspaceagent.Turn{{ID: "ok", MessageID: "m", Status: workspaceagent.TurnSucceeded}, {ID: "bad", MessageID: "bad", Status: workspaceagent.TurnFailed}}, Messages: []workspaceagent.Message{{ID: "old", Role: "user", Text: "old", CreatedAt: earlier}, {ID: "bad", Role: "user", Text: "bad", CreatedAt: now}, {ID: "m", Role: "user", Text: "keep", CreatedAt: now}, {ID: "reply", Role: "assistant", TurnID: "ok", Text: "reply", CreatedAt: now}}}
	messages, err := workspaceagent.ContextMessages(d, "", false)
	if err != nil {
		t.Fatal(err)
	}
	h := workspaceagent.PredictionHistory(messages)
	if len(h) != 2 || h[0].Text != "keep" || h[1].Text != "reply" {
		t.Fatalf("history=%+v", h)
	}
	h = workspaceagent.PredictionHistory([]workspaceagent.Message{{Role: "user", Text: strings.Repeat("x", (12<<10)+1)}})
	if len(h) != 0 {
		t.Fatal("oversized message retained")
	}
}

func TestPredictionCacheBoundAndExpiry(t *testing.T) {
	p := workspaceagent.NewComposerPredictionsForTest(workspaceagent.TestComposerPredictions{Cache: map[workspaceagent.PredictionKey]workspaceagent.PredictionEntry{}, Inflight: map[workspaceagent.PredictionKey]bool{}})
	hash := [32]byte{1}
	for i := range 8 {
		if _, _, err := p.AcquireForTest(workspaceagent.PredictionKeyForTest(workspaceagent.TestPredictionKey{Turn: string(rune('a' + i))}), hash); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := p.AcquireForTest(workspaceagent.PredictionKeyForTest(workspaceagent.TestPredictionKey{Turn: "overflow"}), hash); !errors.Is(err, workspaceagent.ErrSidecarCapacity) {
		t.Fatal(err)
	}
	p.ReleaseForTest(workspaceagent.PredictionKeyForTest(workspaceagent.TestPredictionKey{Turn: "a"}))
	for i := range 257 {
		p.StoreForTest(workspaceagent.PredictionKeyForTest(workspaceagent.TestPredictionKey{Turn: string(rune(1000 + i))}), hash, "text")
	}
	if len(p.CacheForTest()) != 256 {
		t.Fatalf("cache size=%d", len(p.CacheForTest()))
	}
	key := workspaceagent.PredictionKeyForTest(workspaceagent.TestPredictionKey{Turn: "expired"})
	(*p.CachePtrForTest())[key] = workspaceagent.PredictionEntryForTest(workspaceagent.TestPredictionEntry{Text: "stale", Context: hash, Expires: time.Now().Add(-time.Second)})
	if _, cached, err := p.AcquireForTest(key, hash); cached || err != nil {
		t.Fatalf("cached=%v err=%v", cached, err)
	}
}

func TestPredictionCacheInvalidatesChangedHistory(t *testing.T) {
	app, repo, runtime, p, q := predictionFixture(t)
	if _, err := app.PredictComposer(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
	<-runtime.request
	repo.change(func(d *workspaceagent.ConversationDetail) { d.Messages[1].Text = "changed" })
	if _, err := app.PredictComposer(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
	if len(runtime.request) != 1 {
		t.Fatal("changed history reused cache")
	}
}

type predictionPersonalGateway struct {
	*fakePlatformAgentModels
	userSecrets      map[string]string
	userSecretErr    error
	personalGateways map[string]llmgateway.AvailableGateway
}

func (g *predictionPersonalGateway) ResolveUserCredential(_ context.Context, userID, gatewayID string, revision uint64) (string, error) {
	g.credentialRequests = append(g.credentialRequests, credentialResolveRequest{gatewayID: gatewayID, revision: revision})
	if g.userSecretErr != nil {
		return "", g.userSecretErr
	}
	if secret, ok := g.userSecrets[userID]; ok {
		return secret, nil
	}
	return "", llmgateway.ErrSecretUnavailable
}

func (g *predictionPersonalGateway) PersonalProviderGateway(_ context.Context, gatewayID string) (llmgateway.AvailableGateway, error) {
	if gw, ok := g.personalGateways[gatewayID]; ok {
		return gw, nil
	}
	return llmgateway.AvailableGateway{}, llmgateway.ErrNotFound
}

func TestPredictionUsesSessionModelAndPersonalCredentialWithoutPlatformFallback(t *testing.T) {
	gateway := &predictionPersonalGateway{
		fakePlatformAgentModels: &fakePlatformAgentModels{
			defaultErr: errors.New("platform default disabled"),
			byReference: map[llmgateway.ModelRef]llmgateway.ResolvedModel{
				{GatewayID: "gw-session", Model: "session-model"}: {
					GatewayID: "gw-session", GatewayRevision: 4, CredentialRevision: 7, Model: "session-model", ModelID: "session-model-id",
					ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
					BaseURL: "https://session.invalid/v1", MaxOutputTokens: 8192, CredentialSource: llmgateway.CredentialSourceUser,
				},
			},
			available: []llmgateway.AvailableGateway{{
				ID: "gw-session", Revision: 4, BaseURL: "https://session.invalid/v1",
				Models: map[string]llmgateway.Model{
					"session-model": {ProviderID: "openai", ModelID: "session-model-id", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, MaxOutputTokens: 8192},
				},
			}},
		},
		userSecrets: map[string]string{"u": "personal-session-secret"},
	}
	resolver, err := workspaceagent.NewPlatformModelResolver(gateway)
	if err != nil {
		t.Fatal(err)
	}
	app, repo, runtime, p, q := predictionFixture(t)
	(*app.ModelsPtrForTest()) = resolver
	repo.change(func(d *workspaceagent.ConversationDetail) {
		d.Turns[0].Model = workspaceagent.ModelLock{
			GatewayID: "gw-session", GatewayRevision: 4, CredentialRevision: 7, CredentialUserID: "u",
			LogicalModel: "session-model", ProviderID: "openai", ModelID: "session-model-id",
			Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://session.invalid/v1", MaxOutputTokens: 8192,
		}
	})
	got, err := app.PredictComposer(t.Context(), p, q)
	if err != nil || got.Text != "继续分析" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	call := <-runtime.request
	if call.Model != "session-model-id" || call.APIKey != "personal-session-secret" || call.OutputTokenLimit != 0 || gateway.calls != 0 {
		t.Fatalf("call=%+v platformCalls=%d", call, gateway.calls)
	}

	gateway.userSecretErr = llmgateway.ErrSecretUnavailable
	repo.change(func(d *workspaceagent.ConversationDetail) { d.Turns[0].Revision = 3 })
	q.Revision = 3
	if _, err = app.PredictComposer(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("missing personal credential err = %v", err)
	}
}

func TestPredictionUsesCurrentUserDefaultForForeignSharedTurn(t *testing.T) {
	gateway := &predictionPersonalGateway{
		fakePlatformAgentModels: &fakePlatformAgentModels{
			resolved: llmgateway.ResolvedModel{
				GatewayID: "gw-default", GatewayRevision: 2, CredentialRevision: 5, Model: "user-default", ModelID: "user-default-id",
				ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
				BaseURL: "https://default.invalid/v1", MaxOutputTokens: 4096, CredentialSource: llmgateway.CredentialSourceUser,
			},
			byReference: map[llmgateway.ModelRef]llmgateway.ResolvedModel{
				{GatewayID: "gw-default", Model: "user-default"}: {
					GatewayID: "gw-default", GatewayRevision: 2, CredentialRevision: 5, Model: "user-default", ModelID: "user-default-id",
					ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
					BaseURL: "https://default.invalid/v1", MaxOutputTokens: 4096, CredentialSource: llmgateway.CredentialSourceUser,
				},
			},
		},
		userSecrets: map[string]string{"u": "current-user-secret", "other": "foreign-secret"},
	}
	resolver, err := workspaceagent.NewPlatformModelResolver(gateway)
	if err != nil {
		t.Fatal(err)
	}
	app, repo, runtime, p, q := predictionFixture(t)
	(*app.ModelsPtrForTest()) = resolver
	repo.change(func(d *workspaceagent.ConversationDetail) {
		d.Turns[0].Model = workspaceagent.ModelLock{
			GatewayID: "gw-foreign", GatewayRevision: 9, CredentialRevision: 9, CredentialUserID: "other",
			LogicalModel: "foreign-model", ProviderID: "openai", ModelID: "foreign-model-id",
			Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://foreign.invalid/v1", MaxOutputTokens: 8192,
		}
	})
	got, err := app.PredictComposer(t.Context(), p, q)
	if err != nil || got.Text != "继续分析" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	call := <-runtime.request
	if call.Model != "user-default-id" || call.APIKey != "current-user-secret" || gateway.calls != 0 {
		t.Fatalf("call=%+v platformCalls=%d", call, gateway.calls)
	}
}

func TestPredictionSkipsSandboxSubscriptionAndPersonalChatModels(t *testing.T) {
	locks := map[string]workspaceagent.ModelLock{
		"sandbox-subscription": {GatewayID: agentbotv1.OpenAISubscriptionGatewayID, CredentialUserID: "u", ModelID: "gpt-5", LogicalModel: "gpt-5", Protocol: modelconfig.ModelProtocolOpenAIResponses, SubscriptionRevision: "rev-1"},
		"personal-chat":        {Source: workspaceagent.PersonalChatModelSource, ModelID: "gpt-plan", LogicalModel: "gpt-plan", Protocol: modelconfig.ModelProtocolOpenAIResponses},
	}
	for name, lock := range locks {
		t.Run(name, func(t *testing.T) {
			app, repo, runtime, p, q := predictionFixture(t)
			repo.change(func(d *workspaceagent.ConversationDetail) { d.Turns[0].Model = lock })
			got, err := app.PredictComposer(t.Context(), p, q)
			if err != nil || got.Text != "" || len(runtime.request) != 0 {
				t.Fatalf("got=%+v err=%v calls=%d", got, err, len(runtime.request))
			}
		})
	}
}

func TestPredictionFillsAnthropicDefaultOutputTokens(t *testing.T) {
	app, _, runtime, p, q := predictionFixture(t)
	(*app.ModelsPtrForTest()) = workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, Model: "claude-model", APIKey: "secret", BaseURL: "https://invalid", Capabilities: modelv1.Capabilities{MaxOutputTokens: 0}}}
	got, err := app.PredictComposer(t.Context(), p, q)
	if err != nil || got.Text != "继续分析" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	call := <-runtime.request
	if call.MaxOutputTokens != workspaceagent.PredictionAnthropicDefaultLimit || call.OutputTokenLimit != 0 {
		t.Fatalf("call=%+v", call)
	}
}
