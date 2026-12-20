package slack

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestInboundGroupTextThreadAndFileReference(t *testing.T) {
	a, _, seen, _ := fixture(t)
	raw := strings.Replace(humanEnvelope, `"channel_type":"im"`, `"channel_type":"channel","thread_ts":"11.0","files":[{"id":"F1","name":"report.txt","url_private":"https://secret.invalid/file"}]`, 1)
	raw = strings.Replace(raw, `"text":"help"`, `"text":"<@UBOT> help"`, 1)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, raw, 12345))
	if w.Code != http.StatusOK || len(*seen) != 1 {
		t.Fatalf("status=%d events=%d", w.Code, len(*seen))
	}
	e := (*seen)[0]
	if e.RawText != "<@UBOT> help" || e.Text != "help" || e.UnsupportedContent || !e.ReplyInThread || e.ExternalThreadID != "11.0" || e.GroupCoverage != imgateway.CoverageSubscribedMessages {
		t.Fatalf("event=%+v", e)
	}
	if len(e.Attachments) != 1 || e.Attachments[0].ResourceKey != "F1" || e.Attachments[0].MessageID != "12.3" || e.Attachments[0].Name != "report.txt" || strings.Contains(string(e.Payload), "secret.invalid") {
		t.Fatalf("attachments=%+v payload=%s", e.Attachments, e.Payload)
	}
	fileOnly := strings.Replace(humanEnvelope, `"text":"help"`, `"text":"","files":[{"id":"F2","name":"only.txt"}]`, 1)
	w = httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, fileOnly, 12345))
	if w.Code != http.StatusOK || len(*seen) != 2 || !(*seen)[1].UnsupportedContent || len((*seen)[1].Attachments) != 1 {
		t.Fatalf("file only status=%d events=%+v", w.Code, *seen)
	}
	raw = strings.Replace(humanEnvelope, `"channel_type":"im"`, `"channel_type":"channel"`, 1)
	w = httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, raw, 12345))
	if w.Code != http.StatusOK || len(*seen) != 3 || (*seen)[2].ReplyInThread || (*seen)[2].MentionedBot {
		t.Fatalf("ordinary group status=%d events=%+v", w.Code, *seen)
	}
}

func TestReplyPendingPreventsUnknownResultRetry(t *testing.T) {
	a, store, _, _ := fixture(t)
	role := a.cfg.RoleIngress
	r := imgateway.Reply{ID: "reply", Provider: "slack", TenantID: "T1", ChatID: "D1", Text: "working", Streaming: true, Revision: 1, ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	calls := 0
	a.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		return nil, io.ErrUnexpectedEOF
	})
	if err := a.SendBotReply(t.Context(), r); !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("send=%v", err)
	}
	store.mu.Lock()
	r.Delivery = append([]byte(nil), store.raw...)
	store.mu.Unlock()
	if err := a.SendBotReply(t.Context(), r); !errors.Is(err, imgateway.ErrUnavailable) || calls != 1 {
		t.Fatalf("replay=%v calls=%d", err, calls)
	}
}

type failReceiptStore struct {
	raw   json.RawMessage
	calls int
}

func (s *failReceiptStore) SaveReplyDelivery(_ context.Context, _ imgateway.Reply, raw json.RawMessage) error {
	s.calls++
	if s.calls == 2 {
		return errors.New("receipt save failed")
	}
	s.raw = append([]byte(nil), raw...)
	return nil
}

func TestReplyReceiptSaveFailureDoesNotRepost(t *testing.T) {
	a, _, _, posts := fixture(t)
	store := &failReceiptStore{}
	a.cfg.BotReplies = store
	role := a.cfg.RoleIngress
	r := imgateway.Reply{ID: "reply", Provider: "slack", TenantID: "T1", ChatID: "D1", Text: "result", ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if err := a.SendBotReply(t.Context(), r); err == nil || *posts != 1 {
		t.Fatalf("send=%v posts=%d", err, *posts)
	}
	r.Delivery = store.raw
	if err := a.SendBotReply(t.Context(), r); !errors.Is(err, imgateway.ErrUnavailable) || *posts != 1 {
		t.Fatalf("replay=%v posts=%d", err, *posts)
	}
}

func TestReplyRevisionRouteAndRendering(t *testing.T) {
	a, store, _, _ := fixture(t)
	role := a.cfg.RoleIngress
	r := imgateway.Reply{ID: "reply", Provider: "slack", TenantID: "T1", ChatID: "D1", Text: "first", Streaming: true, Revision: 1, ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if err := a.SendBotReply(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	r.Delivery = append([]byte(nil), store.raw...)
	store.mu.Unlock()
	for _, change := range []func(*imgateway.Reply){
		func(r *imgateway.Reply) { r.Revision = 0 },
		func(r *imgateway.Reply) { r.Text = "changed" },
		func(r *imgateway.Reply) { r.ChatID = "C2" },
		func(r *imgateway.Reply) { r.ReplyTo = "other" },
	} {
		bad := r
		change(&bad)
		if err := a.SendBotReply(t.Context(), bad); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	r.Revision = 2
	r.Text = ""
	r.Interaction = &imgateway.InteractionView{Title: "Approval", State: "pending", Actions: []imgateway.InteractionButton{{Label: "approve", ActionToken: "secret-token"}}}
	a.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/chat.update" {
			t.Fatalf("path=%s", req.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		text, _ := body["text"].(string)
		if !strings.Contains(text, "Approval") || !strings.Contains(text, "Console") || strings.Contains(text, "secret-token") || body["ts"] != "12.4" {
			t.Fatalf("body=%+v", body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"D1","ts":"12.4"}`)), Header: http.Header{}}, nil
	})
	if err := a.SendBotReply(t.Context(), r); err != nil {
		t.Fatal(err)
	}
}

func TestConversationSummaries(t *testing.T) {
	views := []struct {
		view *imgateway.ConversationView
		want string
	}{
		{&imgateway.ConversationView{Assistant: &imgateway.AssistantTurnView{State: "running"}}, "running"},
		{&imgateway.ConversationView{Control: &imgateway.SessionControlView{Notice: "control"}}, "control"},
		{&imgateway.ConversationView{Answer: &imgateway.AnswerView{State: "completed"}}, "completed"},
		{&imgateway.ConversationView{Question: &imgateway.UserQuestionView{Message: "question"}}, "question"},
		{&imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{Title: "draft"}}, "draft"},
		{&imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{StatusText: "running"}}, "running"},
	}
	for _, tc := range views {
		got, err := renderReply(imgateway.Reply{View: tc.view})
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatalf("got=%q err=%v", got, err)
		}
	}
}
