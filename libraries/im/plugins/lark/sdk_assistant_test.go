package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
)

type assistantHTTPOperation struct {
	Kind     string
	UUID     string
	Sequence int
	Data     string
}

type assistantHTTPFixture struct {
	t                      *testing.T
	operations             []assistantHTTPOperation
	seen                   map[string]int
	streaming              bool
	dropKind               string
	createCount, sendCount int
}

func newAssistantHTTPFixture(t *testing.T) (*assistantHTTPFixture, *replyDeliveryStoreStub, *SDKAdapter) {
	t.Helper()
	fixture := &assistantHTTPFixture{t: t, seen: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(fixture.handle))
	t.Cleanup(server.Close)
	store := &replyDeliveryStoreStub{}
	client := lark.NewClient("assistant-http-app", "test-secret", lark.WithOpenBaseUrl(server.URL))
	return fixture, store, &SDKAdapter{botReplies: store, platformCards: larkPlatformCardKit{client: client}}
}

func (fixture *assistantHTTPFixture) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
		_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"assistant-token","expire":7200}`))
		return
	}
	if r.Header.Get("Authorization") != "Bearer assistant-token" {
		fixture.t.Errorf("authorization=%q", r.Header.Get("Authorization"))
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fixture.t.Errorf("decode %s: %v", r.URL.Path, err)
	}
	if fixture.handleInitial(w, r, body) {
		return
	}
	operation := fixture.decodeOperation(r, body)
	if operation.Kind == "content" && !fixture.streaming {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":300309,"msg":"Card streaming closed"}`))
		return
	}
	fixture.recordOperation(operation)
	if fixture.dropKind == operation.Kind {
		fixture.dropKind = ""
		connection, _, _ := w.(http.Hijacker).Hijack()
		_ = connection.Close()
		return
	}
	_, _ = w.Write([]byte(`{"code":0}`))
}

func (fixture *assistantHTTPFixture) handleInitial(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
	switch r.URL.Path {
	case "/open-apis/cardkit/v1/cards":
		fixture.createCount++
		if r.Method != http.MethodPost || body["type"] != "card_json" {
			fixture.t.Errorf("create %s: %#v", r.Method, body)
		}
		fixture.streaming, _ = cardStreamingMode(body["data"].(string))
		_, _ = w.Write([]byte(`{"code":0,"data":{"card_id":"card-assistant"}}`))
	case "/open-apis/im/v1/messages":
		fixture.sendCount++
		if r.Method != http.MethodPost || !strings.Contains(body["content"].(string), `"card_id":"card-assistant"`) {
			fixture.t.Errorf("send %s: %#v", r.Method, body)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"message-assistant"}}`))
	default:
		return false
	}
	return true
}

func (fixture *assistantHTTPFixture) decodeOperation(r *http.Request, body map[string]any) assistantHTTPOperation {
	operation := assistantHTTPOperation{UUID: body["uuid"].(string), Sequence: int(body["sequence"].(float64))}
	switch r.URL.Path {
	case "/open-apis/cardkit/v1/cards/card-assistant/elements/reply_content/content":
		operation.Kind, operation.Data = "content", body["content"].(string)
		if r.Method != http.MethodPut {
			fixture.t.Errorf("content method=%s", r.Method)
		}
	case "/open-apis/cardkit/v1/cards/card-assistant/settings":
		operation.Kind, operation.Data = "close", body["settings"].(string)
		streaming, _ := cardStreamingMode(operation.Data)
		if streaming {
			operation.Kind = "reopen"
		}
		if r.Method != http.MethodPatch {
			fixture.t.Errorf("settings method=%s", r.Method)
		}
	case "/open-apis/cardkit/v1/cards/card-assistant":
		operation.Kind, operation.Data = "update", body["card"].(map[string]any)["data"].(string)
		if r.Method != http.MethodPut {
			fixture.t.Errorf("update method=%s", r.Method)
		}
	default:
		fixture.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
	}
	return operation
}

func (fixture *assistantHTTPFixture) recordOperation(operation assistantHTTPOperation) {
	if sequence, exists := fixture.seen[operation.UUID]; exists {
		if sequence != operation.Sequence {
			fixture.t.Errorf("replay changed sequence: %#v", operation)
		}
	} else {
		if operation.Sequence != len(fixture.seen)+1 {
			fixture.t.Errorf("nonmonotonic sequence: %#v", operation)
		}
		fixture.seen[operation.UUID] = operation.Sequence
	}
	fixture.operations = append(fixture.operations, operation)
	switch operation.Kind {
	case "close":
		fixture.streaming = false
	case "reopen":
		fixture.streaming = true
	case "update":
		fixture.streaming, _ = cardStreamingMode(operation.Data)
	}
}

func assistantReply(version uint64, state, text string) imgateway.Reply {
	view := &imgateway.AssistantTurnView{TurnID: "assistant-turn", Version: version, State: state}
	if state == "confirmation_required" {
		view.Confirmation = &imgateway.AssistantConfirmationView{ID: "confirmation-1", OperationID: "task.create", Summary: "确认创建任务"}
	}
	return imgateway.Reply{ID: "assistant-reply", ChatID: "chat-assistant", Revision: int64(version), Text: text, Streaming: state == "running", View: &imgateway.ConversationView{Assistant: view}}
}

func sendAssistantSnapshot(t *testing.T, adapter *SDKAdapter, store *replyDeliveryStoreStub, reply imgateway.Reply) {
	t.Helper()
	if len(store.saved) > 0 {
		reply.Delivery = store.saved[len(store.saved)-1]
	}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
}

// 同一官方 SDK 的本地 HTTP 服务验证闭流、确认、重开与终态，而非仅断言渲染 JSON。
func TestAssistantCardKitOfficialHTTPFullLifecycle(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", "检查完成。"))
	sendAssistantSnapshot(t, adapter, store, assistantReply(2, "confirmation_required", "检查完成。"))
	sendAssistantSnapshot(t, adapter, store, assistantReply(3, "running", "检查完成。\n确认后继续。"))
	sendAssistantSnapshot(t, adapter, store, assistantReply(4, "completed", "检查完成。\n确认后继续。\n已完成。"))
	kinds := []string{}
	for _, operation := range fixture.operations {
		kinds = append(kinds, operation.Kind)
	}
	want := "content,close,update,update,reopen,content,content,close,update"
	if got := strings.Join(kinds, ","); got != want {
		t.Fatalf("operations=%s want=%s", got, want)
	}
	if fixture.createCount != 1 || fixture.sendCount != 1 || fixture.streaming {
		t.Fatalf("fixture=%+v", fixture)
	}
	if !strings.Contains(fixture.operations[2].Data, "assistant_confirm") || strings.Contains(fixture.operations[3].Data, "assistant_confirm") {
		t.Fatal("confirmation controls were not removed before reopen")
	}
	if got := assistantCardText(fixture.operations[3].Data); got != "检查完成。" {
		t.Fatalf("resume prefilled new content: %q", got)
	}
	checkpoint := store.latest(t)
	if checkpoint.CardID != "card-assistant" || checkpoint.AssistantState != "completed" || !checkpoint.Closed {
		t.Fatalf("checkpoint=%+v", checkpoint)
	}
	before := len(fixture.operations)
	sendAssistantSnapshot(t, adapter, store, assistantReply(4, "completed", "检查完成。\n确认后继续。\n已完成。"))
	if len(fixture.operations) != before {
		t.Fatal("terminal replay created another operation")
	}
	stale := assistantReply(3, "running", "旧增量")
	stale.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), stale); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("stale err=%v", err)
	}
}

func TestAssistantCardKitReopenUnknownResultReplaysPersistedOperation(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", "原文"))
	sendAssistantSnapshot(t, adapter, store, assistantReply(2, "confirmation_required", "原文"))
	fixture.dropKind = "reopen"
	resume := assistantReply(3, "running", "原文续答")
	resume.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), resume); err == nil {
		t.Fatal("unknown reopen result was hidden")
	}
	pending := store.latest(t).Pending
	if pending == nil || pending.Kind != "reopen" {
		t.Fatalf("pending=%+v", pending)
	}
	sendAssistantSnapshot(t, adapter, store, resume)
	reopens := []assistantHTTPOperation{}
	for _, operation := range fixture.operations {
		if operation.Kind == "reopen" {
			reopens = append(reopens, operation)
		}
	}
	if len(reopens) != 2 || reopens[0] != reopens[1] {
		t.Fatalf("reopens=%+v", reopens)
	}
	if store.latest(t).Pending != nil || !fixture.streaming {
		t.Fatalf("checkpoint=%+v", store.latest(t))
	}
}

func TestAssistantCardKitExpiredStreamExplicitlyReopens(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", "原文"))
	fixture.streaming = false // 模拟官方10分钟后自动关闭，而非本地超时猜测。
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", "原文续答"))
	kinds := []string{}
	for _, operation := range fixture.operations {
		kinds = append(kinds, operation.Kind)
	}
	if got := strings.Join(kinds, ","); got != "content,reopen,content" {
		t.Fatalf("operations=%s", got)
	}
	if checkpoint := store.latest(t); checkpoint.StreamExpired || checkpoint.Closed || checkpoint.Sequence != 3 {
		t.Fatalf("checkpoint=%+v", checkpoint)
	}
}

func TestAssistantDeliveryRejectsUnrelatedOrTerminalReopen(t *testing.T) {
	for _, current := range []replyDelivery{
		{AssistantTurnID: "another-turn", AssistantVersion: 1},
		{AssistantTurnID: "assistant-turn", AssistantVersion: 2, AssistantState: "confirmation_required"},
		{AssistantTurnID: "assistant-turn", AssistantVersion: 1, AssistantState: "completed"},
	} {
		if err := validateAssistantDelivery(assistantReply(1, "running", "delta"), current); !errors.Is(err, imgateway.ErrConflict) {
			t.Fatalf("current=%+v err=%v", current, err)
		}
	}
	if !assistantTerminal("cancelled") || !assistantTerminal("unknown") {
		t.Fatal("cancelled card can reopen")
	}
}

func TestAssistantCardKitTerminalExpiredStreamUsesStaticFallback(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", "原文"))
	fixture.streaming = false
	sendAssistantSnapshot(t, adapter, store, assistantReply(2, "completed", "完整终态"))
	if len(fixture.operations) != 2 || fixture.operations[1].Kind != "update" {
		t.Fatalf("terminal should not reopen expired stream: %+v", fixture.operations)
	}
	if got := store.latest(t); !got.Closed || got.AssistantState != "completed" || got.AssistantText != "完整终态" {
		t.Fatalf("checkpoint=%+v", got)
	}
}

func TestAssistantCardKitUnknownContentResultRecoversIntoNewerFinal(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	fixture.dropKind = "content"
	if err := adapter.SendBotReply(t.Context(), assistantReply(1, "running", "已保存旧增量")); err == nil {
		t.Fatal("content network result was hidden")
	}
	pending := store.latest(t).Pending
	if pending == nil || pending.Kind != "content" {
		t.Fatalf("pending=%+v", pending)
	}
	sendAssistantSnapshot(t, adapter, store, assistantReply(2, "completed", "完整最终回答"))
	if fixture.operations[0] != fixture.operations[1] {
		t.Fatalf("pending replay changed: %+v", fixture.operations)
	}
	if got := store.latest(t); got.Pending != nil || !got.Closed || got.AssistantText != "完整最终回答" || got.AssistantVersion != 2 {
		t.Fatalf("checkpoint=%+v", got)
	}
}

type assistantLongAnswerRecorder struct{ texts []string }

func (*assistantLongAnswerRecorder) SendLongAnswer(context.Context, string, string, string) error {
	return imgateway.ErrInvalid
}

func (recorder *assistantLongAnswerRecorder) SendBotLongAnswer(_ context.Context, reply imgateway.Reply, _ string) error {
	recorder.texts = append(recorder.texts, reply.Text)
	return nil
}

func TestAssistantLongAnswerOnlySendsCompleteFullText(t *testing.T) {
	_, store, adapter := newAssistantHTTPFixture(t)
	recorder := &assistantLongAnswerRecorder{}
	adapter.longAnswers = recorder
	text := strings.Repeat("完整结果", 5000)
	sendAssistantSnapshot(t, adapter, store, assistantReply(1, "running", text))
	sendAssistantSnapshot(t, adapter, store, assistantReply(2, "confirmation_required", text))
	if len(recorder.texts) != 0 {
		t.Fatal("partial answer file sent before completion")
	}
	sendAssistantSnapshot(t, adapter, store, assistantReply(3, "completed", text))
	if len(recorder.texts) != 1 || recorder.texts[0] != text {
		t.Fatal("final full text was dropped or truncated")
	}
}

func TestAssistantBodyFramesOnlyUseContentDespiteVersionAndElapsedChanges(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	elapsed, input := int64(100), int64(80)
	reply := assistantReply(1, "running", "开头")
	reply.View.Assistant.Insights = &imgateway.AssistantInsights{Model: "actual-model", ElapsedMillis: &elapsed, Tokens: &imgateway.AssistantTokenUsage{Input: &input}}
	sendAssistantSnapshot(t, adapter, store, reply)
	elapsed = 500
	reply.View.Assistant.Version, reply.Revision, reply.Text = 2, 2, "开头，继续"
	sendAssistantSnapshot(t, adapter, store, reply)
	if len(fixture.operations) != 2 || fixture.operations[1].Kind != "content" || fixture.operations[1].Data != reply.Text {
		t.Fatalf("body frame repainted card: %+v", fixture.operations)
	}
	checkpoint := store.latest(t)
	if checkpoint.AssistantVersion != 2 || checkpoint.Sequence != 2 {
		t.Fatalf("checkpoint=%+v", checkpoint)
	}
	elapsed = 900
	reply.View.Assistant.Version, reply.Revision = 3, 3
	saves := len(store.saved)
	sendAssistantSnapshot(t, adapter, store, reply)
	if len(fixture.operations) != 2 || len(store.saved) != saves+1 || store.latest(t).AssistantVersion != 3 {
		t.Fatalf("version-only snapshot made remote call or lost fence: calls=%+v checkpoint=%+v", fixture.operations, store.latest(t))
	}
	stale := assistantReply(2, "running", "旧正文")
	stale.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), stale); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("stale version err=%v", err)
	}
}

func TestAssistantRealUsageAndToolChangesStillRefreshMetadata(t *testing.T) {
	fixture, store, adapter := newAssistantHTTPFixture(t)
	reply := assistantReply(1, "running", "正文")
	sendAssistantSnapshot(t, adapter, store, reply)
	elapsed, input := int64(500), int64(80)
	reply.View.Assistant.Version, reply.Revision = 2, 2
	reply.View.Assistant.Insights = &imgateway.AssistantInsights{ElapsedMillis: &elapsed}
	sendAssistantSnapshot(t, adapter, store, reply)
	if len(fixture.operations) != 1 {
		t.Fatalf("elapsed-only empty insights refreshed card: %+v", fixture.operations)
	}
	reply.View.Assistant.Version, reply.Revision = 3, 3
	reply.View.Assistant.Insights.Tokens = &imgateway.AssistantTokenUsage{Input: &input}
	sendAssistantSnapshot(t, adapter, store, reply)
	if len(fixture.operations) != 2 || fixture.operations[1].Kind != "update" || !strings.Contains(fixture.operations[1].Data, "80 Token") || !strings.Contains(fixture.operations[1].Data, "0.50 秒") {
		t.Fatalf("usage metadata lost: %+v", fixture.operations)
	}
	reply.View.Assistant.Version, reply.Revision = 4, 4
	reply.View.Assistant.Insights.Activities = []imgateway.AssistantActivityView{{ID: "tool-call", Name: "实际工具", Kind: "tool", State: "completed"}}
	sendAssistantSnapshot(t, adapter, store, reply)
	if len(fixture.operations) != 3 || fixture.operations[2].Kind != "update" || !strings.Contains(fixture.operations[2].Data, "实际工具") {
		t.Fatalf("tool metadata lost: %+v", fixture.operations)
	}
}
