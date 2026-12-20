package events

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestTaskEventsReplaysBacklogThenFollowsLiveEvents(t *testing.T) {
	live := make(chan taskcontract.Event, 1)
	live <- taskcontract.Event{Seq: 8, TaskID: "task-1", Type: "task.completed"}
	close(live)
	service := &taskEventService{subscription: taskcontract.Subscription{
		ID:      "subscription-1",
		Backlog: []taskcontract.Event{{Seq: 7, TaskID: "task-1", Type: "task.updated"}},
		Events:  live,
	}}
	request := authorizedRequest(t, http.MethodGet, "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1", "user-1", "workspace-a")
	request.Header.Set("Last-Event-ID", "6")
	recorder := httptest.NewRecorder()

	NewTaskEventsHandler(service).ServeHTTP(recorder, request)

	if service.workspaceID != "workspace-a" || service.taskID != "task-1" || service.afterSequence != 6 {
		t.Fatalf("Subscribe(%q, %q, %d), want workspace-a/task-1/6", service.workspaceID, service.taskID, service.afterSequence)
	}
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("unexpected stream response: status=%d contentType=%q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	payloads := streamPayloads(t, recorder.Body.String())
	if len(payloads) != 2 {
		t.Fatalf("payload count = %d, stream = %q", len(payloads), recorder.Body.String())
	}
	assertEventEnvelope(t, payloads[0], "7", "task.updated", "task-1")
	assertEventEnvelope(t, payloads[1], "8", "task.completed", "task-1")
}

func TestChatEventsReplaysBacklogThenFollowsLiveEvents(t *testing.T) {
	live := make(chan workspaceagent.Event, 1)
	live <- workspaceagent.Event{Cursor: 10, TurnID: "turn-1", Sequence: 2, Type: workspaceagent.EventTurnSucceeded, Data: json.RawMessage(`{"status":"succeeded"}`)}
	close(live)
	service := &chatEventService{subscription: workspaceagent.EventSubscription{
		ID:      "subscription-1",
		Backlog: []workspaceagent.Event{{Cursor: 9, TurnID: "turn-1", Sequence: 1, Type: workspaceagent.EventTurnRunning, Data: json.RawMessage(`{"status":"running"}`)}},
		Events:  live,
	}}
	request := authorizedRequest(t, http.MethodGet, "/api/v1/chat/events?workspaceId=workspace-a&conversationId=conversation-1", "user-1", "workspace-a")
	request.Header.Set("Last-Event-ID", "8")
	recorder := httptest.NewRecorder()

	NewChatEventsHandler(service).ServeHTTP(recorder, request)

	if service.userID != "user-1" || service.workspaceID != "workspace-a" || service.conversationID != "conversation-1" || service.afterCursor != 8 {
		t.Fatalf("SubscribeEvents(%q, %q, %q, %d), want user-1/workspace-a/conversation-1/8", service.userID, service.workspaceID, service.conversationID, service.afterCursor)
	}
	payloads := streamPayloads(t, recorder.Body.String())
	if len(payloads) != 2 {
		t.Fatalf("payload count = %d, stream = %q", len(payloads), recorder.Body.String())
	}
	assertEventEnvelope(t, payloads[0], "9", "turn.running", "conversation-1")
	assertEventEnvelope(t, payloads[1], "10", "turn.succeeded", "conversation-1")
}

func TestEventHandlersRejectInvalidCursorBeforeStartingStream(t *testing.T) {
	for name, handler := range map[string]http.Handler{
		"task": NewTaskEventsHandler(&taskEventService{}),
		"chat": NewChatEventsHandler(&chatEventService{}),
	} {
		t.Run(name, func(t *testing.T) {
			path := "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1"
			if name == "chat" {
				path = "/api/v1/chat/events?workspaceId=workspace-a&conversationId=conversation-1"
			}
			request := authorizedRequest(t, http.MethodGet, path, "user-1", "workspace-a")
			request.Header.Set("Last-Event-ID", "not-a-cursor")
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusBadRequest || recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatalf("response status=%d contentType=%q", recorder.Code, recorder.Header().Get("Content-Type"))
			}
			var got struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if got.Code != "stream.cursor.invalid" {
				t.Fatalf("code = %q", got.Code)
			}
		})
	}
}

func TestEventHandlersRejectUnauthorizedAndNotFoundBeforeStartingStream(t *testing.T) {
	t.Run("authentication required", func(t *testing.T) {
		service := &taskEventService{}
		request := httptest.NewRequest(http.MethodGet, "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1", nil)
		recorder := httptest.NewRecorder()

		NewTaskEventsHandler(service).ServeHTTP(recorder, request)

		assertJSONFailure(t, recorder, http.StatusUnauthorized, "auth.required")
		if service.calls != 0 {
			t.Fatalf("subscription was called before authentication: %d", service.calls)
		}
	})

	t.Run("workspace forbidden", func(t *testing.T) {
		service := &taskEventService{}
		request := authorizedRequest(t, http.MethodGet, "/api/v1/task/events?workspaceId=workspace-b&taskId=task-1", "user-1", "workspace-a")
		recorder := httptest.NewRecorder()

		NewTaskEventsHandler(service).ServeHTTP(recorder, request)

		assertJSONFailure(t, recorder, http.StatusForbidden, "workspace.access.forbidden")
		if service.calls != 0 {
			t.Fatalf("subscription was called before authorization: %d", service.calls)
		}
	})

	t.Run("chat ownership is not found", func(t *testing.T) {
		service := &chatEventService{err: workspaceagent.ErrNotFound}
		request := authorizedRequest(t, http.MethodGet, "/api/v1/chat/events?workspaceId=workspace-a&conversationId=conversation-1", "user-1", "workspace-a")
		recorder := httptest.NewRecorder()

		NewChatEventsHandler(service).ServeHTTP(recorder, request)

		assertJSONFailure(t, recorder, http.StatusNotFound, "chat.conversation.not_found")
	})

	t.Run("task not found", func(t *testing.T) {
		service := &taskEventService{err: taskcontract.ErrTaskNotFound}
		request := authorizedRequest(t, http.MethodGet, "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1", "user-1", "workspace-a")
		recorder := httptest.NewRecorder()

		NewTaskEventsHandler(service).ServeHTTP(recorder, request)

		assertJSONFailure(t, recorder, http.StatusNotFound, "task.not_found")
	})
}

func TestTaskEventHandlerStopsWhenClientDisconnects(t *testing.T) {
	live := make(chan taskcontract.Event)
	service := &taskEventService{subscription: taskcontract.Subscription{ID: "subscription-1", Events: live}}
	service.started = make(chan struct{})
	ctx, cancel := context.WithCancel(iam.WithPrincipal(context.Background(), iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-a"}}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})

	go func() {
		NewTaskEventsHandler(service).ServeHTTP(recorder, request)
		close(done)
	}()
	select {
	case <-service.started:
	case <-time.After(time.Second):
		t.Fatal("subscription was not started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after client disconnect")
	}
}

func TestTaskEventHandlerWritesHeartbeatForQuietLiveStream(t *testing.T) {
	live := make(chan taskcontract.Event)
	service := &taskEventService{subscription: taskcontract.Subscription{ID: "subscription-1", Events: live}}
	go func() {
		time.Sleep(30 * time.Millisecond)
		close(live)
	}()
	request := authorizedRequest(t, http.MethodGet, "/api/v1/task/events?workspaceId=workspace-a&taskId=task-1", "user-1", "workspace-a")
	recorder := httptest.NewRecorder()

	taskEventsHandler{service: service, heartbeatInterval: time.Millisecond}.ServeHTTP(recorder, request)

	if !strings.Contains(recorder.Body.String(), ": keep-alive\n\n") {
		t.Fatalf("quiet stream did not emit a heartbeat: %q", recorder.Body.String())
	}
}

type taskEventService struct {
	subscription  taskcontract.Subscription
	err           error
	calls         int
	workspaceID   string
	taskID        string
	afterSequence uint64
	started       chan struct{}
}

func (service *taskEventService) Subscribe(_ context.Context, workspaceID, taskID string, afterSequence uint64) (taskcontract.Subscription, error) {
	service.calls++
	service.workspaceID, service.taskID, service.afterSequence = workspaceID, taskID, afterSequence
	if service.started != nil {
		close(service.started)
	}
	return service.subscription, service.err
}

type chatEventService struct {
	subscription   workspaceagent.EventSubscription
	err            error
	calls          int
	userID         string
	workspaceID    string
	conversationID string
	afterCursor    uint64
}

func (service *chatEventService) SubscribeEvents(_ context.Context, userID, workspaceID, conversationID string, afterCursor uint64) (workspaceagent.EventSubscription, error) {
	service.calls++
	service.userID, service.workspaceID, service.conversationID, service.afterCursor = userID, workspaceID, conversationID, afterCursor
	return service.subscription, service.err
}

func authorizedRequest(t *testing.T, method, target, userID, workspaceID string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	return request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}))
}

func streamPayloads(t *testing.T, stream string) []map[string]json.RawMessage {
	t.Helper()
	var values []map[string]json.RawMessage
	for _, frame := range strings.Split(strings.TrimSpace(stream), "\n\n") {
		for _, line := range strings.Split(frame, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			value := map[string]json.RawMessage{}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &value); err != nil {
				t.Fatalf("decode event frame %q: %v", line, err)
			}
			values = append(values, value)
		}
	}
	return values
}

func assertEventEnvelope(t *testing.T, value map[string]json.RawMessage, eventID, eventType, resourceID string) {
	t.Helper()
	var got struct {
		EventID    string          `json:"eventId"`
		Type       string          `json:"type"`
		ResourceID string          `json:"resourceId"`
		Revision   uint64          `json:"revision"`
		Payload    json.RawMessage `json:"payload"`
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal event payload: %v", err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("decode event envelope: %v", err)
	}
	if got.EventID != eventID || got.Type != eventType || got.ResourceID != resourceID || got.Revision != 0 || len(got.Payload) == 0 {
		t.Fatalf("event = %#v", got)
	}
}

func assertJSONFailure(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status || recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("response status=%d contentType=%q body=%s", recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
	var got struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Code != code {
		t.Fatalf("code = %q, want %q", got.Code, code)
	}
}

var _ taskcontract.EventService = (*taskEventService)(nil)
var _ WorkspaceAgentEventService = (*chatEventService)(nil)
