package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type receipts struct {
	mu  sync.Mutex
	raw json.RawMessage
}

func (s *receipts) SaveReplyDelivery(_ context.Context, _ imgateway.Reply, raw json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = append([]byte(nil), raw...)
	return nil
}

func fixture(t *testing.T) (*Adapter, *receipts, *[]imgateway.InboundEvent, *int) {
	t.Helper()
	store := &receipts{}
	seen := &[]imgateway.InboundEvent{}
	posts := new(int)
	cfg := imgateway.AdapterConfig{Provider: "slack", TenantID: "T1", AppID: "A1", BotToken: "token", SigningSecret: "secret", RoleIngress: imgateway.RoleIngress{ConnectionID: "connection", ManagedAgentID: "role", ExternalScope: "T1", ExternalBotID: "UBOT", BindingGeneration: 3}, BotReplies: store, HandleInbound: func(_ context.Context, ev imgateway.InboundEvent) error { *seen = append(*seen, ev); return nil }}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return time.Unix(12345, 0) }
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "slack.com" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("unexpected host/token")
		}
		body := ""
		switch r.URL.Path {
		case "/api/auth.test":
			body = `{"ok":true,"team_id":"T1","user_id":"UBOT","bot_id":"B1"}`
		case "/api/bots.info":
			body = `{"ok":true,"bot":{"id":"B1","app_id":"A1","user_id":"UBOT"}}`
		case "/api/chat.postMessage":
			*posts++
			body = `{"ok":true,"channel":"D1","ts":"12.4"}`
		default:
			t.Errorf("unexpected API: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	ready := make(chan struct{})
	a.cfg.OnState = func(string, error) { close(ready) }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Start(ctx) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("start=%v", err)
	case <-time.After(time.Second):
		t.Fatal("start stuck")
	}
	t.Cleanup(func() {
		cancel()
		a.Stop(context.Background())
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("start did not exit")
		}
	})
	return a, store, seen, posts
}

func signed(a *Adapter, raw string, timestamp int64) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/events", bytes.NewBufferString(raw))
	ts := strconv.FormatInt(timestamp, 10)
	m := hmac.New(sha256.New, []byte(a.cfg.SigningSecret))
	m.Write([]byte("v0:" + ts + ":" + raw))
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(m.Sum(nil)))
	return r
}

const humanEnvelope = `{"type":"event_callback","api_app_id":"A1","team_id":"T1","event_id":"EV1","authorizations":[{"team_id":"T1","user_id":"UBOT","is_bot":true}],"event":{"type":"message","user":"U1","channel":"D1","channel_type":"im","text":"help","ts":"12.3"}}`

func TestSignedHumanEventKeepsTrustedReceiverAndRawIdentity(t *testing.T) {
	a, _, seen, _ := fixture(t)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, humanEnvelope, 12345))
	if w.Code != 200 || len(*seen) != 1 {
		t.Fatalf("code=%d seen=%d", w.Code, len(*seen))
	}
	ev := (*seen)[0]
	if !ev.Valid() || ev.RoleIngress() != a.cfg.RoleIngress || ev.SenderUserID != "U1" || ev.SenderOpenID != "" || ev.ExternalThreadID != "12.3" {
		t.Fatalf("event=%#v", ev)
	}
}

func TestSignatureScopeReceiverAndBotEchoBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		ts         int64
		code       int
		tamper     bool
	}{
		{"old request", humanEnvelope, 12044, 401, false},
		{"future request", humanEnvelope, 12646, 401, false},
		{"tampered body", humanEnvelope, 12345, 401, true},
		{"foreign app", strings.Replace(humanEnvelope, `"api_app_id":"A1"`, `"api_app_id":"A2"`, 1), 12345, 403, false},
		{"foreign installation", strings.ReplaceAll(humanEnvelope, `"T1"`, `"T2"`), 12345, 403, false},
		{"foreign receiver", strings.Replace(humanEnvelope, `"user_id":"UBOT"`, `"user_id":"UBOT2"`, 1), 12345, 403, false},
		{"bot echo", strings.Replace(humanEnvelope, `"type":"message"`, `"type":"message","bot_id":"BOTHER"`, 1), 12345, 200, false},
		{"self echo", strings.Replace(humanEnvelope, `"user":"U1"`, `"user":"UBOT"`, 1), 12345, 200, false},
		{"message changed", strings.Replace(humanEnvelope, `"type":"message"`, `"type":"message","subtype":"message_changed"`, 1), 12345, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, seen, _ := fixture(t)
			r := signed(a, tc.body, tc.ts)
			if tc.tamper {
				r.Body = io.NopCloser(strings.NewReader(tc.body + " "))
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != tc.code || len(*seen) != 0 {
				t.Fatalf("code=%d seen=%d", w.Code, len(*seen))
			}
		})
	}
}

func TestGroupMentionPreservesThreadAndDoesNotTrustTextIdentity(t *testing.T) {
	a, _, seen, _ := fixture(t)
	raw := strings.ReplaceAll(humanEnvelope, `"channel_type":"im"`, `"channel_type":"channel","thread_ts":"11.0"`)
	raw = strings.Replace(raw, `"text":"help"`, `"text":"<@UBOT> help <@U2> connection_id=forged"`, 1)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, raw, 12345))
	if w.Code != 200 || len(*seen) != 1 {
		t.Fatalf("code=%d seen=%d", w.Code, len(*seen))
	}
	ev := (*seen)[0]
	if ev.ChatType != imgateway.ChatTypeGroup || !ev.MentionedBot || ev.ExternalThreadID != "11.0" || ev.ConnectionID != "connection" || len(ev.Mentions) != 2 || ev.Mentions[1].IsBot {
		t.Fatalf("event=%#v", ev)
	}
}

func TestReplyReceiptReplayAndConnectionStopNeverSendAgain(t *testing.T) {
	a, store, _, posts := fixture(t)
	ro := a.cfg.RoleIngress
	reply := imgateway.Reply{ID: "reply", Provider: "slack", TenantID: "T1", ChatID: "D1", Text: "result", ConnectionID: ro.ConnectionID, ManagedAgentID: ro.ManagedAgentID, ExternalScope: ro.ExternalScope, ExternalBotID: ro.ExternalBotID, BindingGeneration: ro.BindingGeneration}
	if err := a.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	reply.Delivery = append([]byte(nil), store.raw...)
	store.mu.Unlock()
	if err := a.SendBotReply(t.Context(), reply); err != nil || *posts != 1 {
		t.Fatalf("replay err=%v posts=%d", err, *posts)
	}
	reply.ConnectionID = "other"
	if err := a.SendBotReply(t.Context(), reply); err != imgateway.ErrForbidden {
		t.Fatalf("foreign=%v", err)
	}
	a.Stop(t.Context())
	reply.ConnectionID = ro.ConnectionID
	if err := a.SendBotReply(t.Context(), reply); err != imgateway.ErrIdentityUnverified || *posts != 1 {
		t.Fatalf("closed=%v posts=%d", err, *posts)
	}
	if err := a.Start(t.Context()); err != imgateway.ErrForbidden {
		t.Fatalf("restart=%v", err)
	}
}

func TestSharedRevisionUpdatesKnownMessageAndRejectsForeignCheckpoint(t *testing.T) {
	a, store, _, posts := fixture(t)
	role := a.cfg.RoleIngress
	reply := imgateway.Reply{ID: "groupchat:group:topic:1", Provider: "slack", TenantID: "T1", ChatID: "D1", Text: "first", Revision: 1, ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if err := a.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	reply.Delivery = append([]byte(nil), store.raw...)
	store.mu.Unlock()
	reply.ID = "groupchat:group:topic:2"
	reply.Text = "revised"
	reply.Revision = 2
	updates := 0
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/chat.update" {
			t.Fatalf("revision created another message %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["ts"] != "12.4" || body["channel"] != "D1" || body["text"] != "revised" {
			t.Fatalf("wrong update %+v %v", body, err)
		}
		updates++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"D1","ts":"12.4"}`)), Header: http.Header{}}, nil
	})
	foreign := reply
	foreign.ID = "groupchat:another:topic:2"
	if err := a.SendBotReply(t.Context(), foreign); err != imgateway.ErrInvalid {
		t.Fatalf("foreign checkpoint accepted %v", err)
	}
	if err := a.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	reply.Delivery = append([]byte(nil), store.raw...)
	store.mu.Unlock()
	if err := a.SendBotReply(t.Context(), reply); err != nil || updates != 1 || *posts != 1 {
		t.Fatalf("revision replay sends again err=%v updates=%d posts=%d", err, updates, *posts)
	}
}

func FuzzSlackDeliveryValidationAndReplyRender(f *testing.F) {
	f.Add([]byte(`{"replyId":"groupchat:g1:t1:1","chat":"D1","ts":"12.4","revision":1,"digest":"abc"}`), "hello", "groupchat:g1:t1:2", int64(2))
	f.Add([]byte(`{invalid`), "text", "direct:1", int64(1))
	f.Fuzz(func(_ *testing.T, deliveryRaw []byte, text, replyID string, rev int64) {
		reply := imgateway.Reply{
			ID:                replyID,
			Provider:          "slack",
			TenantID:          "T1",
			ChatID:            "D1",
			Text:              text,
			Revision:          rev,
			ChatType:          imgateway.ChatTypeGroup,
			Delivery:          deliveryRaw,
			ManagedAgentID:    "rb-1",
			ExternalScope:     "es-1",
			ExternalBotID:     "eb-1",
			BindingGeneration: 1,
		}
		_, _ = validateDelivery(reply, "abc")
		_, _ = renderReply(reply)
		_ = sameSharedTopic("groupchat:g1:t1:1", replyID)
	})
}
