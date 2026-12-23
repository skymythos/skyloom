package conversation_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresCardKitStreamingRecoveryKeepsLatestAnswer(t *testing.T) {
	for _, failure := range []string{"none", "send", "content", "stream_closed", "static"} {
		t.Run(failure, func(t *testing.T) {
			ctx := t.Context()
			pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			store := botchannel.NewPostgresStore(pool)
			if err := store.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			event := botchannel.Event{Provider: "feishu", TenantID: "tenant", EventID: "event", MessageID: "source", ChatID: "chat", SenderID: "sender", Text: "你好"}
			if err := store.Enqueue(ctx, event); err != nil {
				t.Fatal(err)
			}
			job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "producer", time.Now().Add(time.Second), time.Minute)
			if err != nil || job == nil {
				t.Fatalf("job %v %v", job, err)
			}
			reply := botchannel.Reply{ID: "reply", Event: event, Text: "第一段", Streaming: failure != "static", ReplyTo: "source"}
			if err := store.PublishProgress(ctx, *job, reply); err != nil {
				t.Fatal(err)
			}
			state := &cardKitServer{}
			if failure == "send" || failure == "content" {
				state.failure = failure
			}
			server := httptest.NewServer(state)
			t.Cleanup(server.Close)
			adapter, err := larkplugin.NewOfficialSDKAdapter(imgateway.AdapterConfig{Provider: "feishu", TenantID: "tenant", AppID: "test-app", AppSecret: "test-secret", Domain: server.URL, BotReplies: store, HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }})
			if err != nil {
				t.Fatal(err)
			}
			claim := func() *botchannel.Reply {
				t.Helper()
				value, claimErr := store.ClaimReply(ctx, event.Provider, event.TenantID, "sender", time.Now().Add(2*time.Second), time.Minute)
				if claimErr != nil || value == nil {
					t.Fatalf("reply %v %v", value, claimErr)
				}
				return value
			}
			first := claim()
			err = adapter.SendBotReply(ctx, first.GatewayReply())
			if failure == "send" || failure == "content" {
				if err == nil {
					t.Fatal("expected delivery failure")
				}
				if err := store.RetryReply(ctx, *first, time.Now(), "network"); err != nil {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if err := store.FinishReply(ctx, *first); err != nil {
					t.Fatal(err)
				}
			}
			state.failure = ""
			if failure == "static" {
				if state.creates != 1 || state.sends != 1 || len(state.contents) != 0 {
					t.Fatalf("static command was not delivered once: %#v", state)
				}
				return
			}
			if failure == "stream_closed" {
				state.failure = "stream_closed"
			}
			reply.Text, reply.Streaming = "第一段，完整最终答复", false
			reply.Session = &botchannel.Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: "source", UserID: "user", Mode: "assistant", History: []botchannel.Message{{Role: "user", Text: event.Text}, {Role: "assistant", Text: reply.Text}}}
			if err := store.FinishJob(ctx, *job, nil, nil, &reply, nil); err != nil {
				t.Fatal(err)
			}
			final := claim()
			if err := adapter.SendBotReply(ctx, final.GatewayReply()); err != nil {
				t.Fatalf("recover final: %v", err)
			}
			if err := store.FinishReply(ctx, *final); err != nil {
				t.Fatal(err)
			}
			if state.creates != 1 {
				t.Fatalf("created duplicate card: %#v", state)
			}
			if state.updates != 1 || state.closes != 0 || !strings.Contains(state.update, reply.Text) || !strings.Contains(state.update, `"streaming_mode":false`) || !strings.Contains(state.update, `"action":"reply_followup"`) {
				t.Fatalf("final card lost text, close state or answer actions: %#v", state)
			}
			if failure != "stream_closed" && (len(state.contents) == 0 || state.contents[len(state.contents)-1] != reply.Text) {
				t.Fatalf("final cumulative content missing: %#v", state)
			}
			stored, err := store.FindReply(ctx, reply.ID)
			if err != nil || stored.ExternalMessageID != "message-1" || !stored.GatewayReply().AnswerActions {
				t.Fatalf("final reply identity or action snapshot missing: %#v %v", stored, err)
			}
		})
	}
}

type cardKitServer struct {
	failure                         string
	creates, sends, closes, updates int
	contents                        []string
	update                          string
}

func (server *cardKitServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	if request.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
		_, _ = io.WriteString(writer, `{"code":0,"tenant_access_token":"token","expire":7200}`)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	switch request.URL.Path {
	case "/open-apis/cardkit/v1/cards":
		server.creates++
		_, _ = io.WriteString(writer, `{"code":0,"data":{"card_id":"card-1"}}`)
	case "/open-apis/im/v1/messages":
		server.sends++
		if server.failure == "send" {
			_, _ = io.WriteString(writer, `{"code":999}`)
			return
		}
		_, _ = io.WriteString(writer, `{"code":0,"data":{"message_id":"message-1"}}`)
	case "/open-apis/cardkit/v1/cards/card-1/elements/reply_content/content":
		content, _ := body["content"].(string)
		server.contents = append(server.contents, content)
		if server.failure == "content" {
			_, _ = io.WriteString(writer, `{"code":999}`)
			return
		}
		if server.failure == "stream_closed" {
			_, _ = io.WriteString(writer, `{"code":200850}`)
			return
		}
		_, _ = io.WriteString(writer, `{"code":0}`)
	case "/open-apis/cardkit/v1/cards/card-1/settings":
		server.closes++
		_, _ = io.WriteString(writer, `{"code":0}`)
	case "/open-apis/cardkit/v1/cards/card-1":
		server.updates++
		card, _ := body["card"].(map[string]any)
		server.update, _ = card["data"].(string)
		_, _ = io.WriteString(writer, `{"code":0}`)
	default:
		writer.WriteHeader(http.StatusNotFound)
	}
}
