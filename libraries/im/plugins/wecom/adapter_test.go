package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

type testStore struct {
	mu         sync.Mutex
	deliveries []json.RawMessage
	replies    []imgateway.Reply
}

func (s *testStore) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, reply)
	s.deliveries = append(s.deliveries, append(json.RawMessage(nil), raw...))
	return nil
}
func (s *testStore) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.deliveries) }

func testConfig(events chan imgateway.InboundEvent, store *testStore) imgateway.AdapterConfig {
	role := imgateway.RoleIngress{ConnectionID: "c", ManagedAgentID: "role", ExternalScope: "scope", ExternalBotID: "bot", BindingGeneration: 1}
	return imgateway.AdapterConfig{Provider: "wecom", TenantID: "scope", BotID: "bot", BotSecret: "test-secret", RoleIngress: role, BotReplies: store, HandleInbound: func(_ context.Context, event imgateway.InboundEvent) error { events <- event; return nil }}
}
func replyFor(cfg imgateway.AdapterConfig) imgateway.Reply {
	r := cfg.RoleIngress
	return imgateway.Reply{ID: "reply", Provider: "wecom", TenantID: "scope", ChatID: "user", ChatType: imgateway.ChatTypeDirect, Text: "hello", Revision: 1, ConnectionID: r.ConnectionID, ManagedAgentID: r.ManagedAgentID, ExternalScope: r.ExternalScope, ExternalBotID: r.ExternalBotID, BindingGeneration: r.BindingGeneration}
}

type serverFrame struct {
	Command string `json:"cmd"`
	Headers struct {
		RequestID string `json:"req_id"`
	} `json:"headers"`
	Body json.RawMessage `json:"body"`
}
type testServer struct {
	server *httptest.Server
	conn   chan *websocket.Conn
	frames chan serverFrame
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	s := &testServer{conn: make(chan *websocket.Conn, 1), frames: make(chan serverFrame, 20)}
	up := websocket.Upgrader{}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		s.conn <- conn
		for {
			var f serverFrame
			if conn.ReadJSON(&f) != nil {
				return
			}
			s.frames <- f
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}
func (s *testServer) next(t *testing.T) serverFrame {
	t.Helper()
	select {
	case f := <-s.frames:
		return f
	case <-time.After(2 * time.Second):
		t.Fatal("frame timeout")
		return serverFrame{}
	}
}
func ack(t *testing.T, conn *websocket.Conn, f serverFrame, code any) {
	t.Helper()
	body := map[string]any{"headers": map[string]string{"req_id": f.Headers.RequestID}}
	if code != nil {
		body["errcode"] = code
	}
	if err := conn.WriteJSON(body); err != nil {
		t.Fatal(err)
	}
}
func startTestAdapter(t *testing.T, s *testServer, cfg imgateway.AdapterConfig) (*Adapter, *websocket.Conn, <-chan error) {
	t.Helper()
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.url = "ws" + strings.TrimPrefix(s.server.URL, "http")
	a.ackTimeout = 200 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- a.Start(context.Background()) }()
	conn := <-s.conn
	f := s.next(t)
	if f.Command != "aibot_subscribe" || !strings.Contains(string(f.Body), `"bot_id":"bot"`) || !strings.Contains(string(f.Body), `"secret":"test-secret"`) {
		t.Fatalf("subscribe %s %s", f.Command, f.Body)
	}
	ack(t, conn, f, 0)
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		a.mu.Lock()
		ready := a.ready
		a.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-deadline:
			t.Fatal("not ready")
		case <-ticker.C:
		}
	}
	t.Cleanup(func() { _ = a.Stop(context.Background()) })
	return a, conn, done
}

func TestWireInboundAndConfirmedDelivery(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 4)
	store := &testStore{}
	cfg := testConfig(events, store)
	a, conn, _ := startTestAdapter(t, s, cfg)
	msg := `{"cmd":"aibot_msg_callback","headers":{"req_id":"event"},"body":{"msgid":"m1","aibotid":"bot","chatid":"g1","chattype":"group","from":{"userid":"alice"},"msgtype":"text","text":{"content":"@助手 hi"}}}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-events:
		if got.SenderKind != imgateway.SenderKindUser || !got.MentionedBot || got.ExternalChatID != "g1" || got.RoleIngress() != cfg.RoleIngress {
			t.Fatalf("bad event %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("missing inbound")
	}
	r := replyFor(cfg)
	result := make(chan error, 1)
	go func() { result <- a.SendBotReply(context.Background(), r) }()
	f := s.next(t)
	if f.Command != "aibot_send_msg" {
		t.Fatalf("command %s", f.Command)
	}
	var body struct {
		ChatID   string `json:"chatid"`
		ChatType int    `json:"chat_type"`
		Type     string `json:"msgtype"`
		Markdown struct {
			Content string `json:"content"`
		} `json:"markdown"`
	}
	if json.Unmarshal(f.Body, &body) != nil || body.ChatID != "user" || body.ChatType != 1 || body.Type != "markdown" || body.Markdown.Content != "hello" {
		t.Fatalf("body %s", f.Body)
	}
	if store.count() != 1 {
		t.Fatal("pending checkpoint missing")
	}
	ack(t, conn, f, 0)
	if err := <-result; err != nil || store.count() != 2 {
		t.Fatalf("result %v store %d", err, store.count())
	}
}

func TestRejectUntrustedSourceAndFencedReply(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 1)
	store := &testStore{}
	cfg := testConfig(events, store)
	a, conn, _ := startTestAdapter(t, s, cfg)
	msg := `{"cmd":"aibot_msg_callback","headers":{"req_id":"e"},"body":{"msgid":"m","aibotid":"bot","chattype":"single","from":{"userid":"alice"},"msgtype":"text","text":{"content":"hi"},"compat_info":{"source":"channel"}}}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	r := replyFor(cfg)
	r.BindingGeneration++
	if err := a.SendBotReply(context.Background(), r); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("fencing: %v", err)
	}
	select {
	case <-events:
		t.Fatal("untrusted event")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestAckRequiresExplicitCodeAndStopReclaimsWaiter(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	a, conn, _ := startTestAdapter(t, s, cfg)
	result := make(chan error, 1)
	go func() { result <- a.SendBotReply(context.Background(), replyFor(cfg)) }()
	f := s.next(t)
	ack(t, conn, f, nil)
	if err := <-result; !errors.Is(err, imgateway.ErrUnavailable) || store.count() != 1 {
		t.Fatalf("missing code: %v", err)
	}
	go func() { result <- a.SendBotReply(context.Background(), replyFor(cfg)) }()
	_ = s.next(t)
	if err := a.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, imgateway.ErrUnavailable) {
			t.Fatalf("stop: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter leaked")
	}
	if store.count() != 2 {
		t.Fatal("unexpected checkpoint count")
	}
}
