package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	botgovernance "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
)

const (
	fakeLarkToken   = "t-fake-tenant-access-token"
	fakeLarkRunLink = "https://console.test/w/workspace-a/agents/runs/"
)

type fakeLarkRequest struct {
	Path          string
	ReceiveIDType string
	Authorization string
	Body          map[string]any
}

// fakeLark 模拟飞书开放平台中投递会用到的两个端点，并记录每一次发消息请求。
type fakeLark struct {
	mu         sync.Mutex
	tokens     int
	sends      []fakeLarkRequest
	rejections int
	rejectCode int
	rejectMsg  string
	unexpected []string
}

func newFakeLark(t *testing.T) (*fakeLark, *httptest.Server) {
	t.Helper()
	fake := &fakeLark{}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	return fake, server
}

func (fake *fakeLark) serve(w http.ResponseWriter, r *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/open-apis/auth/v3/tenant_access_token/internal":
		fake.tokens++
		_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"`+fakeLarkToken+`","expire":7200}`)
	case "/open-apis/im/v1/messages":
		request := fakeLarkRequest{Path: r.URL.Path, ReceiveIDType: r.URL.Query().Get("receive_id_type"), Authorization: r.Header.Get("Authorization")}
		_ = json.NewDecoder(r.Body).Decode(&request.Body)
		fake.sends = append(fake.sends, request)
		if fake.rejections > 0 {
			fake.rejections--
			code, msg := 230002, "bot is not in the chat, tenant_access_token "+fakeLarkToken
			if fake.rejectCode != 0 {
				code, msg = fake.rejectCode, fake.rejectMsg
			}
			_, _ = fmt.Fprintf(w, `{"code":%d,"msg":%q}`, code, msg)
			return
		}
		_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"om_fake"}}`)
	default:
		fake.unexpected = append(fake.unexpected, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (fake *fakeLark) rejectNext(count int) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.rejections = count
	fake.rejectCode = 0
}

func (fake *fakeLark) rejectNextWith(count, code int, msg string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.rejections = count
	fake.rejectCode = code
	fake.rejectMsg = msg
}

func (fake *fakeLark) received() []fakeLarkRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]fakeLarkRequest(nil), fake.sends...)
}

// content 返回消息正文中的全部文本。飞书把 content 编码成 JSON 字符串，
// 再次解码后拼成一个字符串，便于断言子串。
func (request fakeLarkRequest) content(t *testing.T) string {
	t.Helper()
	raw, _ := request.Body["content"].(string)
	var decoded any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("content is not JSON: %q: %v", raw, err)
	}
	var texts []string
	var walk func(any)
	walk = func(value any) {
		switch typed := value.(type) {
		case string:
			texts = append(texts, typed)
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case map[string]any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(decoded)
	return strings.Join(texts, "\n")
}

// flowEventSource 把原始 Run 终态事件交给真实的 ParseFlowCompletion。群绑定的
// 连接由 Postgres 投影完成（flow_completion_postgres_test.go 覆盖），这里只补上
// 租户字段，让入队的复核仍由真实的 Application 执行。
type flowEventSource struct {
	events   [][]byte
	lists    atomic.Int32
	provider string
}

func (source *flowEventSource) ListFlowCompletions(context.Context, int) ([]conversation.FlowCompletion, error) {
	source.lists.Add(1)
	completions := []conversation.FlowCompletion{}
	for _, raw := range source.events {
		completion, ok := conversation.ParseFlowCompletion(raw)
		if !ok {
			continue
		}
		completion.Locator.Provider, completion.Locator.TenantID = "lark", "tenant-a"
		if source.provider != "" {
			completion.Locator.Provider = source.provider
		}
		completions = append(completions, completion)
	}
	return completions, nil
}

// immediateRetryStore 让失败的发件箱行立即可再次领取，避免测试等待平方退避。
type immediateRetryStore struct {
	*conversationtest.MemoryRepository
}

func (store immediateRetryStore) RetryOutbox(ctx context.Context, id, worker, token string, _ time.Time, reason string, maxAttempts int) error {
	return store.MemoryRepository.RetryOutbox(ctx, id, worker, token, time.Now().Add(-time.Second), reason, maxAttempts)
}

type allowlistRepository struct {
	enforce bool
	chats   map[string]bool
}

func (repository allowlistRepository) AllowlistEntryExists(_ context.Context, _, _, chatID string) (bool, error) {
	return repository.chats[chatID], nil
}

func (repository allowlistRepository) GetPolicy(_ context.Context, workspaceID string) (botgovernance.WorkspacePolicy, error) {
	return botgovernance.WorkspacePolicy{WorkspaceID: workspaceID, EnforceChatAllowlist: repository.enforce}, nil
}

type flowDeliveryFixture struct {
	lark        *fakeLark
	repository  *conversationtest.MemoryRepository
	application *conversation.Application
	source      *flowEventSource
	worker      *imgateway.DeliveryWorker
	relay       *conversation.FlowCompletionRelay
	relayErrors []error
	errorsMu    sync.Mutex
}

// newFlowDeliveryFixture 组装真实的 FlowCompletionRelay、Application、DeliveryWorker 和
// 指向假飞书的 SDKAdapter。group-1 是 workspace-a 中已启用的群绑定。
func newFlowDeliveryFixture(t *testing.T, events ...[]byte) *flowDeliveryFixture {
	return newFlowDeliveryFixtureForProvider(t, "lark", events...)
}

func newFlowDeliveryFixtureForProvider(t *testing.T, provider string, events ...[]byte) *flowDeliveryFixture {
	t.Helper()
	application, repository, _ := newGroupApplication(t)
	fake, server := newFakeLark(t)
	adapter, err := lark.NewOfficialSDKAdapter(imgateway.AdapterConfig{
		Provider: provider, TenantID: "tenant-a", AppID: "cli_fake", AppSecret: "fake-secret", Domain: server.URL,
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: application.AuthorizeDelivery,
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := imgateway.NewDeliveryWorker(immediateRetryStore{repository}, adapter, "fake-lark-worker", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.SetChannelScope(provider, "tenant-a"); err != nil {
		t.Fatal(err)
	}
	source := &flowEventSource{events: events, provider: provider}
	relay, err := conversation.NewFlowCompletionRelay(source, application, "https://console.test/")
	if err != nil {
		t.Fatal(err)
	}
	return &flowDeliveryFixture{lark: fake, repository: repository, application: application, source: source, worker: worker, relay: relay}
}

// relayOnce 让 relay 完整轮询至少两次，再停止。
func (fixture *flowDeliveryFixture) relayOnce(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	start := fixture.source.lists.Load()
	go func() {
		defer close(done)
		fixture.relay.Run(ctx, time.Millisecond, 20, func(err error) {
			fixture.errorsMu.Lock()
			defer fixture.errorsMu.Unlock()
			fixture.relayErrors = append(fixture.relayErrors, err)
		})
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for fixture.source.lists.Load() < start+3 {
		select {
		case <-deadline.C:
			t.Fatal("relay did not poll the source")
		case <-ticker.C:
		}
	}
	cancel()
	<-done
}

func (fixture *flowDeliveryFixture) deliver(t *testing.T, rounds int) {
	t.Helper()
	for range rounds {
		fixture.worker.RunOnce(t.Context())
	}
}

func (fixture *flowDeliveryFixture) outbox(runID string) (conversation.Outbox, bool) {
	return fixture.repository.OutboxByKey(conversation.FlowCompletionDedupeKey(conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a"}, runID))
}

func (fixture *flowDeliveryFixture) outboxCount() int {
	return fixture.repository.OutboxCount()
}

func (fixture *flowDeliveryFixture) relayFailures() []error {
	fixture.errorsMu.Lock()
	defer fixture.errorsMu.Unlock()
	return append([]error(nil), fixture.relayErrors...)
}

func (fixture *flowDeliveryFixture) requireNoUnexpectedCalls(t *testing.T) {
	t.Helper()
	fixture.lark.mu.Lock()
	defer fixture.lark.mu.Unlock()
	if len(fixture.lark.unexpected) != 0 {
		t.Fatalf("fake Lark received unexpected calls: %v", fixture.lark.unexpected)
	}
}

func runEvent(eventType, runID, data string) []byte {
	return flowEventBody(eventType, `{"runId":"`+runID+`",`+data+`}`)
}

func TestFlowCompletionIsDeliveredToFakeLarkGroup(t *testing.T) {
	long := strings.Repeat("结", 1020)
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","status":"succeeded","conclusion":"`+long+`","deliverTo":{"externalChatId":"group-1"}`))

	fixture.relayOnce(t)
	fixture.deliver(t, 2)

	sends := fixture.lark.received()
	if len(sends) != 1 {
		t.Fatalf("want one message, got %d: %#v", len(sends), sends)
	}
	send := sends[0]
	if send.ReceiveIDType != "chat_id" || send.Body["receive_id"] != "group-1" || send.Authorization != "Bearer "+fakeLarkToken {
		t.Fatalf("send=%#v", send)
	}
	text := send.content(t)
	for _, want := range []string{"流程「日报」已完成", "**结果**\n" + long, fakeLarkRunLink + "run-1", "查看运行"} {
		if !strings.Contains(text, want) {
			t.Fatalf("message lacks %q:\n%s", want, text)
		}
	}
	if send.Body["msg_type"] != "interactive" {
		t.Fatal("completion was not sent as a native card", send.Body["msg_type"])
	}
	if value, ok := fixture.outbox("run-1"); !ok || value.State != conversation.OutboxDelivered || value.Attempts != 1 {
		t.Fatalf("outbox=%#v ok=%v", value, ok)
	}
	if got := fixture.relayFailures(); len(got) != 0 {
		t.Fatalf("relay errors: %v", got)
	}
	fixture.requireNoUnexpectedCalls(t)
}

func TestFailedFlowCompletionShowsSanitizedFailure(t *testing.T) {
	fixture := newFlowDeliveryFixture(t,
		runEvent("cowork.run.failed", "run-failed", `"definitionName":"日报","failure":"节点 build 退出码 2","deliverTo":{"externalChatId":"group-1"}`),
		runEvent("cowork.run.failed", "run-internal", `"definitionName":"日报","failure":"MCP server deepwiki: startup was cancelled","deliverTo":{"externalChatId":"group-1"}`),
	)

	fixture.relayOnce(t)
	fixture.deliver(t, 1)

	sends := fixture.lark.received()
	if len(sends) != 2 {
		t.Fatalf("want two messages, got %d", len(sends))
	}
	var shown, hidden string
	for _, send := range sends {
		text := send.content(t)
		if strings.Contains(text, "runs/run-failed") {
			shown = text
		} else {
			hidden = text
		}
	}
	if !strings.Contains(shown, "流程「日报」执行失败") || !strings.Contains(shown, "失败原因：节点 build 退出码 2") {
		t.Fatalf("shown=%q", shown)
	}
	if strings.Contains(hidden, "MCP server") || strings.Contains(hidden, "失败原因") || !strings.Contains(hidden, "执行失败") {
		t.Fatalf("hidden=%q", hidden)
	}
}

func TestFlowCompletionRetriesAfterSendFailure(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","conclusion":"完成","deliverTo":{"externalChatId":"group-1"}`))
	fixture.lark.rejectNext(2)

	fixture.relayOnce(t)
	fixture.deliver(t, 1)
	value, _ := fixture.outbox("run-1")
	if value.State != conversation.OutboxQueued || value.Attempts != 1 || !strings.HasPrefix(value.LastError, "delivery failed: ") || strings.Contains(value.LastError, fakeLarkToken) {
		t.Fatalf("after first failure: %#v", value)
	}

	fixture.deliver(t, 3)
	value, _ = fixture.outbox("run-1")
	if value.State != conversation.OutboxDelivered || value.Attempts != 3 {
		t.Fatalf("after retries: %#v", value)
	}
	if sends := fixture.lark.received(); len(sends) != 3 {
		t.Fatalf("want 3 send attempts, got %d", len(sends))
	}
}

func TestFlowCompletionDeadLettersAfterRepeatedSendFailure(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","deliverTo":{"externalChatId":"group-1"}`))
	fixture.lark.rejectNext(1000)

	fixture.relayOnce(t)
	fixture.deliver(t, 12)

	value, _ := fixture.outbox("run-1")
	if value.State != conversation.OutboxDeadLetter || value.Attempts != 8 || value.DeadLetteredAt == nil || strings.Contains(value.LastError, fakeLarkToken) {
		t.Fatalf("outbox=%#v", value)
	}
	if sends := fixture.lark.received(); len(sends) != 8 {
		t.Fatalf("want 8 send attempts, got %d", len(sends))
	}
}

func TestRunWithoutDeliverToSendsNothing(t *testing.T) {
	fixture := newFlowDeliveryFixture(t,
		runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","conclusion":"完成"`),
		runEvent("cowork.run.succeeded", "run-2", `"deliverTo":{"externalChatId":" "}`),
		runEvent("cowork.run.created", "run-3", `"deliverTo":{"externalChatId":"group-1"}`),
	)

	fixture.relayOnce(t)
	fixture.deliver(t, 2)

	if count := fixture.outboxCount(); count != 0 {
		t.Fatalf("outbox rows=%d", count)
	}
	if sends := fixture.lark.received(); len(sends) != 0 {
		t.Fatalf("sends=%#v", sends)
	}
	if got := fixture.relayFailures(); len(got) != 0 {
		t.Fatalf("relay errors: %v", got)
	}
}

func TestFlowCompletionNeedsEnabledGroupBindingInRunWorkspace(t *testing.T) {
	for name, test := range map[string]struct {
		chat    string
		prepare func(*testing.T, *flowDeliveryFixture)
		wantErr error
	}{
		"unbound chat": {chat: "group-unbound", wantErr: conversation.ErrNotFound},
		"disabled binding": {chat: "group-1", wantErr: conversation.ErrForbidden, prepare: func(t *testing.T, fixture *flowDeliveryFixture) {
			binding, err := fixture.repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-1")
			if err != nil {
				t.Fatal(err)
			}
			previous := binding.Revision
			binding.Enabled = false
			if err = fixture.repository.PutChatBinding(t.Context(), binding, previous); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","deliverTo":{"externalChatId":"`+test.chat+`"}`))
			if test.prepare != nil {
				test.prepare(t, fixture)
			}

			fixture.relayOnce(t)
			fixture.deliver(t, 2)

			if fixture.outboxCount() != 0 || len(fixture.lark.received()) != 0 {
				t.Fatalf("a Run reached Lark without a usable binding: rows=%d sends=%d", fixture.outboxCount(), len(fixture.lark.received()))
			}
			failures := fixture.relayFailures()
			if len(failures) == 0 || !errors.Is(failures[0], test.wantErr) {
				t.Fatalf("relay errors: %v", failures)
			}
		})
	}
}

func TestFlowCompletionHonorsWorkspaceChatAllowlist(t *testing.T) {
	for name, test := range map[string]struct {
		policy      allowlistRepository
		wantSends   int
		wantOutcome conversation.OutboxState
	}{
		"enforcement off":          {policy: allowlistRepository{}, wantSends: 1, wantOutcome: conversation.OutboxDelivered},
		"enforced and listed":      {policy: allowlistRepository{enforce: true, chats: map[string]bool{"group-1": true}}, wantSends: 1, wantOutcome: conversation.OutboxDelivered},
		"enforced and not listed":  {policy: allowlistRepository{enforce: true, chats: map[string]bool{"group-other": true}}, wantOutcome: conversation.OutboxDeadLetter},
		"enforced with empty list": {policy: allowlistRepository{enforce: true}, wantOutcome: conversation.OutboxDeadLetter},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","deliverTo":{"externalChatId":"group-1"}`))
			service, err := botgovernance.New(test.policy)
			if err != nil {
				t.Fatal(err)
			}
			fixture.application.SetChatAllowlist(service)

			fixture.relayOnce(t)
			fixture.deliver(t, 10)

			value, _ := fixture.outbox("run-1")
			if value.State != test.wantOutcome || len(fixture.lark.received()) != test.wantSends {
				t.Fatalf("outbox=%#v sends=%d", value, len(fixture.lark.received()))
			}
		})
	}
}
