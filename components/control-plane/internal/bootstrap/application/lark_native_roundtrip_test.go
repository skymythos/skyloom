package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	"github.com/jackc/pgx/v5/pgxpool"
)

// legacyRoundtripBackend 固定外部账号映射并重建升级前已受理的 running 输入。
// 后续待确认状态、卡片回调、业务写入和投递复验仍使用正式实现与真实 Postgres。
type legacyRoundtripBackend struct {
	*larkPlatformBackend
	userID string
}

func (b legacyRoundtripBackend) Resolve(context.Context, botchannel.Event) (botchannel.Actor, error) {
	return botchannel.Actor{UserID: b.userID}, nil
}

func (b legacyRoundtripBackend) Process(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input) (botchannel.Result, error) {
	return processLegacyAssistant(b.larkPlatformBackend, ctx, actor, session, input)
}

type nativeRoundtripProvider struct {
	mu            sync.Mutex
	calls         int
	sequence      int
	creates       int
	sends         int
	settings      []bool
	cards         []string
	contents      []string
	deltaReady    chan struct{}
	releaseDelta  chan struct{}
	reportReady   chan struct{}
	releaseReport chan struct{}
}

func (p *nativeRoundtripProvider) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
		_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"native-test-token","expire":7200}`))
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", 400)
		return
	}
	if seq, ok := body["sequence"].(float64); ok {
		if int(seq) <= p.sequence {
			http.Error(w, "sequence did not increase", http.StatusConflict)
			return
		}
		p.sequence = int(seq)
	}
	p.cardRequest(w, r, body)
}

func (p *nativeRoundtripProvider) cardRequest(w http.ResponseWriter, r *http.Request, body map[string]any) {
	switch r.URL.Path {
	case "/open-apis/cardkit/v1/cards":
		p.creates++
		_, _ = w.Write([]byte(`{"code":0,"data":{"card_id":"native-roundtrip-card"}}`))
	case "/open-apis/im/v1/messages/native-question/reply", "/open-apis/im/v1/messages":
		p.sends++
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"native-answer"}}`))
	case "/open-apis/cardkit/v1/cards/native-roundtrip-card/settings":
		var settings struct {
			Config struct {
				Streaming bool `json:"streaming_mode"`
			} `json:"config"`
		}
		_ = json.Unmarshal([]byte(body["settings"].(string)), &settings)
		p.settings = append(p.settings, settings.Config.Streaming)
		_, _ = w.Write([]byte(`{"code":0}`))
	case "/open-apis/cardkit/v1/cards/native-roundtrip-card":
		raw, _ := json.Marshal(body)
		p.cards = append(p.cards, string(raw))
		_, _ = w.Write([]byte(`{"code":0}`))
	case "/open-apis/cardkit/v1/cards/native-roundtrip-card/elements/reply_content/content":
		p.contents = append(p.contents, body["content"].(string))
		_, _ = w.Write([]byte(`{"code":0}`))
	default:
		http.Error(w, r.URL.Path, 404)
	}
}

func (p *nativeRoundtripProvider) model(w http.ResponseWriter, request *http.Request) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	var output []any
	switch call {
	case 1:
		output = []any{nativeToolCall("describe", platformDescribeTool, `{"operationId":"personalInstructionsSave"}`)}
	case 2:
		output = []any{nativeMessage("准备保存你的个人指令。"), nativeToolCall("save", platformInvokeTool, `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"回答使用中文","expectedRevision":0}}`)}
	default:
		output = []any{nativeMessage("已根据真实操作回执保存你的个人指令。")}
	}
	var pause func()
	if call == 2 || call == 3 {
		pause = func() {
			ready, release := p.deltaReady, p.releaseDelta
			if call == 3 {
				ready, release = p.reportReady, p.releaseReport
			}
			close(ready)
			select {
			case <-release:
			case <-request.Context().Done():
			}
		}
	}
	nativeResponseStream(w, output, pause)
}

func nativeToolCall(id, name, args string) any {
	return map[string]any{"id": id, "type": "function_call", "status": "completed", "call_id": id, "name": name, "arguments": args}
}

func nativeMessage(text string) any {
	return map[string]any{"id": "message", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": text}}}
}

func nativeResponseStream(w http.ResponseWriter, output []any, pause func()) {
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(kind string, value map[string]any) {
		value["type"] = kind
		raw, _ := json.Marshal(value)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, raw)
	}
	emit("response.created", map[string]any{"response": map[string]any{"id": "response", "object": "response", "status": "in_progress", "output": []any{}}})
	for i, item := range output {
		emit("response.output_item.added", map[string]any{"output_index": i, "item": item})
		if message := item.(map[string]any); message["type"] == "message" {
			part := message["content"].([]any)[0].(map[string]any)
			emit("response.output_text.delta", map[string]any{"item_id": "message", "output_index": i, "content_index": 0, "delta": part["text"]})
			if pause != nil {
				w.(http.Flusher).Flush()
				pause()
			}
		}
		emit("response.output_item.done", map[string]any{"output_index": i, "item": item})
	}
	emit("response.completed", map[string]any{"response": map[string]any{"id": "response", "object": "response", "status": "completed", "output": output, "usage": map[string]int{"input_tokens": 120, "output_tokens": 20, "total_tokens": 140}}})
}

func nativeTestAdapter(t *testing.T, store *botchannel.PostgresStore, server string) *larkplugin.SDKAdapter {
	t.Helper()
	adapter, err := larkplugin.NewOfficialSDKAdapter(imgateway.AdapterConfig{
		Provider: "lark", TenantID: "native-tenant", AppID: "native-app", AppSecret: "native-secret", Domain: server, BotReplies: store,
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func nativePumpReplies(t *testing.T, engine *botchannel.Engine) {
	t.Helper()
	for range 12 {
		worked, err := engine.StepReply(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
	t.Fatal("reply pump did not settle")
}

// 旧 running 回合恢复走真实 Runtime SSE、Bot Postgres、Guard、官方 SDK HTTP 和回调入站，
// 不用于模拟新默认私聊入口；使用本机供应商替身，不代表飞书租户或模型供应商的业务验收。
func TestLarkLegacyAssistantCardStreamingConfirmationContinuation(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := botchannel.NewPostgresStore(pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	provider := &nativeRoundtripProvider{deltaReady: make(chan struct{}), releaseDelta: make(chan struct{}), reportReady: make(chan struct{}), releaseReport: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	t.Cleanup(server.Close)
	modelServer := httptest.NewServer(http.HandlerFunc(provider.model))
	t.Cleanup(modelServer.Close)
	identity, principal := newLarkBackendIdentity(t)
	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	bridge, mux := newPlatformOperationBridge(), http.NewServeMux()
	if err = bridge.Bind(mux, identity, idempotencytest.NewMemoryStore()); err != nil {
		t.Fatal(err)
	}
	mux.Handle("POST /api/v1/account/ai-instructions-save", bridge.Authenticator(&platformBridgeExternalAuth{}).Middleware(httpidentity.New(httpidentity.Config{PersonalInstructions: identity})))
	models := platformAssistantModelsFixture{}
	models.model = stubModelForNativeTest(modelServer.URL)
	observedRuntime := &platformAssistantRuntimeFixture{run: func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		result, runErr := runtime.Run(ctx, request)
		if runErr != nil {
			t.Logf("runtime presentation=%#v err=%v", result.Presentation, runErr)
		}
		return result, runErr
	}}
	assistant, err := newLarkPlatformAssistant(observedRuntime, models, identity, bridge)
	if err != nil {
		t.Fatal(err)
	}
	backend := legacyRoundtripBackend{larkPlatformBackend: &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, Assistant: assistant, Now: func() time.Time { return time.Now().UTC() }}}, userID: principal.SubjectID}
	guard := larkPlatformGuard{Backend: backend, sender: nativeTestAdapter(t, store, server.URL)}
	engine, err := botchannel.NewEngine(store, guard, guard, "lark", "native-tenant", "native-worker", "")
	if err != nil {
		t.Fatal(err)
	}
	nativeRunConfirmation(t, store, engine, guard, identity, principal, provider)
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if provider.creates != 1 || provider.sends != 1 || provider.calls != 3 {
		t.Fatalf("creates=%d sends=%d modelCalls=%d", provider.creates, provider.sends, provider.calls)
	}
	if !strings.Contains(fmt.Sprint(provider.settings), "false true") {
		t.Fatalf("stream close/reopen missing: %v", provider.settings)
	}
}

func stubModelForNativeTest(url string) modelconfig.FrozenModel {
	return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: url, APIKey: "native-model-secret", Model: "native-test-model", Capabilities: modelv1.Capabilities{ContextWindowTokens: 32768, MaxOutputTokens: 1024}}
}

func nativeRunConfirmation(t *testing.T, store *botchannel.PostgresStore, engine *botchannel.Engine, guard larkPlatformGuard, identity *iam.Service, principal iam.Principal, provider *nativeRoundtripProvider) {
	t.Helper()
	event := botchannel.Event{Provider: "lark", TenantID: "native-tenant", ChatID: "native-chat", EventID: "native-event", MessageID: "native-question", SenderID: "native-sender", Text: "把我的个人指令设为回答使用中文"}
	if err := store.Enqueue(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	nativeStreamPhase(t, engine, provider, provider.deltaReady, provider.releaseDelta, "准备保存")
	nativePumpReplies(t, engine)
	key := botchannel.Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: principal.SubjectID}
	session, err := store.LoadSession(t.Context(), key)
	if err != nil || session.AssistantTurn == nil || session.AssistantTurn.State != "confirmation_required" {
		t.Fatalf("pending session=%#v err=%v", session, err)
	}
	if got, err := identity.GetPersonalInstructions(t.Context(), principal); err != nil || got.Revision != 0 {
		t.Fatalf("write executed before confirmation: %#v %v", got, err)
	}
	turn := session.AssistantTurn
	original, err := store.FindReply(t.Context(), turn.ReplyID)
	if err != nil || original.ExternalMessageID != "native-answer" {
		t.Fatalf("production delivery checkpoint lost locator: %#v %v", original, err)
	}
	actions, err := botchannel.NewReplyActions(store, guard, nil)
	if err != nil {
		t.Fatal(err)
	}
	callback := imgateway.CardActionEvent{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ChatID, ExternalMessageID: original.ExternalMessageID, SenderExternalID: event.SenderID,
		Action: imgateway.CardAction{Action: "assistant_confirm", ReplyID: original.ID, Control: &imgateway.ControlAction{Revision: turn.Version, Value: turn.Pending.ID}}}
	if err = actions.HandleCardAction(t.Context(), callback); err != nil {
		t.Fatal(err)
	}
	if err = actions.HandleCardAction(t.Context(), callback); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = engine.StepJob(t.Context()); err != nil {
			t.Fatal(err)
		}
		nativePumpReplies(t, engine)
	}
	nativeStreamPhase(t, engine, provider, provider.reportReady, provider.releaseReport, "真实操作回执")
	nativePumpReplies(t, engine)
	final, err := store.FindReply(t.Context(), original.ID)
	if err != nil || final.View == nil || final.View.Assistant == nil || final.View.Assistant.State != "completed" || !strings.Contains(final.Text, "真实操作回执") {
		t.Fatalf("final reply=%#v err=%v", final, err)
	}
	insights := final.View.Assistant.Insights
	if insights == nil || insights.Tokens == nil || insights.Tokens.Input == nil || *insights.Tokens.Input != 360 || insights.ModelCalls != 3 {
		t.Fatalf("real runtime usage not propagated: %#v", insights)
	}
	if insights.Tokens.CacheRead != nil || insights.Tokens.CacheWrite != nil || insights.Context == nil || insights.Context.UsedTokens == nil || *insights.Context.UsedTokens != 120 || len(insights.Context.Breakdown) != 0 {
		t.Fatalf("missing fields fabricated or context accumulated: %#v", insights)
	}
	if insights.Cost == nil || insights.Cost.HasAmount() {
		t.Fatalf("missing price fabricated a cost: %#v", insights.Cost)
	}
	observedWrite := false
	for _, activity := range insights.Activities {
		if strings.HasPrefix(activity.ID, "confirmed-operation:") && activity.Name == "personalInstructionsSave" && activity.State == "completed" && activity.ElapsedMillis != nil {
			observedWrite = true
		}
	}
	if !observedWrite {
		t.Fatalf("actual confirmed API execution absent: %#v", insights.Activities)
	}
	if got, err := identity.GetPersonalInstructions(t.Context(), principal); err != nil || got.Revision != 1 || got.Text != "回答使用中文" {
		t.Fatalf("confirmed operation not executed exactly once: %#v %v", got, err)
	}
}

func nativeStreamPhase(t *testing.T, engine *botchannel.Engine, provider *nativeRoundtripProvider, ready, release chan struct{}, expected string) {
	t.Helper()
	finished := make(chan error, 1)
	go func() { _, err := engine.StepJob(t.Context()); finished <- err }()
	select {
	case <-ready:
	case err := <-finished:
		t.Fatalf("runtime stopped before stream: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("runtime stream did not start")
	}
	// 按真实发送路径消费流式快照；不是直接给终态回执注入 messageId。
	deadline := time.Now().Add(5 * time.Second)
	for {
		nativePumpReplies(t, engine)
		provider.mu.Lock()
		seen := strings.Contains(strings.Join(provider.contents, "\n"), expected)
		provider.mu.Unlock()
		if seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream snapshot was not delivered")
		}
		poll := time.NewTimer(10 * time.Millisecond)
		<-poll.C
	}
	close(release)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not pause for confirmation")
	}
}
