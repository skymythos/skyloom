package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubPlatformActions struct {
	got []imgateway.CardActionEvent
}

func (s *stubPlatformActions) HandleCardAction(_ context.Context, ev imgateway.CardActionEvent) error {
	s.got = append(s.got, ev)
	return nil
}

func TestDingTalkPlatformModeCorpBoundaryAndOutbox(t *testing.T) {
	store := &receiptStore{}
	actions := &stubPlatformActions{}
	cfg := imgateway.AdapterConfig{
		Provider:          "dingtalk",
		TenantID:          "corp-1",
		AppID:             "app-1",
		AppSecret:         "secret-1",
		BotReplies:        store,
		Actions:           actions,
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	if _, err := a.normalize(botMessage{ConversationType: "1", MessageID: "m1", SenderStaffID: "u1", SenderID: "s1", SenderCorpID: "other-corp", ChatbotUserID: "bot", MessageType: "text"}); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("cross corp allowed: %v", err)
	}
	var gotPath string
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		body := `{"accessToken":"tok"}`
		if strings.Contains(r.URL.Path, "oToMessages") {
			body = `{"processQueryKey":"pk-1"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	raw, _ := json.Marshal(imgateway.OutboxPayload{Provider: "dingtalk", TenantID: "corp-1", ExternalUserID: "u1", Text: "结果通知"})
	if err := a.SendOutbox(t.Context(), imgateway.Outbox{ID: "ob1", Kind: imgateway.OutboxKindFlowCompleted, Payload: raw}); err != nil || !strings.Contains(gotPath, "oToMessages") {
		t.Fatalf("err=%v path=%s", err, gotPath)
	}
	cb := streamMessage{Data: `{"outTrackId":"track-1","userId":"u1","corpId":"corp-1","spaceId":"dtv1.card//IM_ROBOT.u1","cardActionData":{"cardPrivateData":{"params":{"action":"assistant_confirm","replyId":"r1"}}}}`}
	cb.Headers.MessageID = "cb-1"
	if _, err := a.handleCardCallback(t.Context(), cb); err != nil || len(actions.got) != 1 || actions.got[0].ExternalMessageID != "track-1" {
		t.Fatalf("callback err=%v got=%+v", err, actions.got)
	}
}

func TestDingTalkSendDirectMarkdownByUserID(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body := `{"accessToken":"tok"}`
		if strings.Contains(r.URL.Path, "oToMessages") {
			body = `{"processQueryKey":"pk-2"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	if err := sendDirectMarkdownWithBase(t.Context(), defaultAPIBase, client, "k", "s", "r", "u1", "通知", "内容"); err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}
