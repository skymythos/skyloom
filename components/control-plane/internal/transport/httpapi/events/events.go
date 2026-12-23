// Package events adapts durable Task and Workspace Agent event subscriptions
// into the HTTP Query/Command API's one-way SSE transport.
package events

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

const defaultHeartbeatInterval = 20 * time.Second

// WorkspaceAgentEventService is deliberately limited to chat event replay and
// follow. It keeps the HTTP Adapter independent of unrelated chat commands.
type WorkspaceAgentEventService interface {
	SubscribeEvents(context.Context, string, string, string, uint64) (workspaceagent.EventSubscription, error)
}

// NewTaskEventsHandler creates the handler for GET /api/v1/task/events.
func NewTaskEventsHandler(service taskcontract.EventService) http.Handler {
	return taskEventsHandler{service: service, heartbeatInterval: defaultHeartbeatInterval}
}

// NewChatEventsHandler creates the handler for GET /api/v1/chat/events.
func NewChatEventsHandler(service WorkspaceAgentEventService) http.Handler {
	return chatEventsHandler{service: service, heartbeatInterval: defaultHeartbeatInterval}
}

type taskEventsHandler struct {
	service           taskcontract.EventService
	heartbeatInterval time.Duration
}

func (handler taskEventsHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if !requireGET(writer, request) {
		return
	}
	values, ok := requiredQuery(writer, request, "taskId")
	if !ok {
		return
	}
	workspaceID, taskID := values.String("workspaceId"), values.String("taskId")
	if !validIdentifier(workspaceID) || !validIdentifier(taskID) {
		invalidQuery(writer, request)
		return
	}
	if _, err := authz.RequireWorkspace(request.Context(), workspaceID); err != nil {
		authorizationFailure(writer, request, err)
		return
	}
	afterSequence, err := sse.ParseLastEventID(request)
	if err != nil {
		invalidCursor(writer, request)
		return
	}
	if handler.service == nil {
		unavailable(writer, request, "task.events.unavailable", "Task event streaming is unavailable.")
		return
	}
	subscription, err := handler.service.Subscribe(request.Context(), workspaceID, taskID, afterSequence)
	if err != nil {
		switch {
		case errors.Is(err, taskcontract.ErrTaskNotFound):
			response.Failure(writer, request, response.Fault{Status: http.StatusNotFound, Code: "task.not_found", Info: "The task was not found."})
		default:
			unavailable(writer, request, "task.events.unavailable", "Task event streaming is unavailable.")
		}
		return
	}

	stream := sse.Begin(writer)
	for _, event := range subscription.Backlog {
		if stream.Event(taskEvent(taskID, event)) != nil {
			return
		}
	}
	streamTaskEvents(request.Context(), stream, taskID, subscription.Events, handler.heartbeatInterval)
}

type chatEventsHandler struct {
	service           WorkspaceAgentEventService
	heartbeatInterval time.Duration
}

func (handler chatEventsHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if !requireGET(writer, request) {
		return
	}
	values, ok := requiredQuery(writer, request, "conversationId")
	if !ok {
		return
	}
	workspaceID, conversationID := values.String("workspaceId"), values.String("conversationId")
	if !validIdentifier(workspaceID) || !validIdentifier(conversationID) {
		invalidQuery(writer, request)
		return
	}
	principal, err := authz.RequireWorkspace(request.Context(), workspaceID)
	if err != nil {
		authorizationFailure(writer, request, err)
		return
	}
	afterCursor, err := sse.ParseLastEventID(request)
	if err != nil {
		invalidCursor(writer, request)
		return
	}
	if handler.service == nil {
		unavailable(writer, request, "chat.events.unavailable", "Chat event streaming is unavailable.")
		return
	}
	subscription, err := handler.service.SubscribeEvents(request.Context(), principal.SubjectID, workspaceID, conversationID, afterCursor)
	if err != nil {
		switch {
		case errors.Is(err, workspaceagent.ErrSandboxWaking):
			unavailable(writer, request, "chat.sandbox_waking", "个人开发沙箱正在唤醒中，会话就绪后将自动加载。")
		case errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired):
			response.Failure(writer, request, response.Fault{Status: http.StatusConflict, Code: "chat.sandbox_recovery_required", Info: "个人开发沙箱需要恢复或清理后才能继续使用，请前往个人沙箱设置处理。"})
		case errors.Is(err, workspaceagent.ErrAgentServerUnavailable):
			unavailable(writer, request, "chat.agent_server_unavailable", "开发机暂不可用，请恢复连接后重试。")

		case errors.Is(err, workspaceagent.ErrNotFound):
			// Conversation ownership is intentionally represented as not found so a
			// member cannot use this endpoint to probe another user's conversation.
			response.Failure(writer, request, response.Fault{Status: http.StatusNotFound, Code: "chat.conversation.not_found", Info: "The conversation was not found."})
		case errors.Is(err, workspaceagent.ErrInvalid):
			invalidQuery(writer, request)
		default:
			unavailable(writer, request, "chat.events.unavailable", "Chat event streaming is unavailable.")
		}
		return
	}

	stream := sse.Begin(writer)
	for _, event := range subscription.Backlog {
		if stream.Event(chatEvent(conversationID, event)) != nil {
			return
		}
	}
	streamChatEvents(request.Context(), stream, conversationID, subscription.Events, handler.heartbeatInterval)
}

func streamTaskEvents(ctx context.Context, stream *sse.Writer, taskID string, events <-chan taskcontract.Event, heartbeatInterval time.Duration) {
	heartbeats := time.NewTicker(normalizeHeartbeatInterval(heartbeatInterval))
	defer heartbeats.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeats.C:
			if stream.Heartbeat() != nil {
				return
			}
		case event, ok := <-events:
			if !ok || stream.Event(taskEvent(taskID, event)) != nil {
				return
			}
		}
	}
}

func streamChatEvents(ctx context.Context, stream *sse.Writer, conversationID string, events <-chan workspaceagent.Event, heartbeatInterval time.Duration) {
	heartbeats := time.NewTicker(normalizeHeartbeatInterval(heartbeatInterval))
	defer heartbeats.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeats.C:
			if stream.Heartbeat() != nil {
				return
			}
		case event, ok := <-events:
			if !ok || stream.Event(chatEvent(conversationID, event)) != nil {
				return
			}
		}
	}
}

func normalizeHeartbeatInterval(value time.Duration) time.Duration {
	if value <= 0 {
		return defaultHeartbeatInterval
	}
	return value
}

// eventEnvelope is the stable payload inside every SSE event. Task and Chat
// domains do not currently expose a resource revision on their event models;
// Revision therefore remains 0. Cursor/Seq must not be substituted because
// they are resume positions, not optimistic-concurrency revisions.
type eventEnvelope struct {
	EventID    string `json:"eventId"`
	Type       string `json:"type"`
	ResourceID string `json:"resourceId"`
	Revision   uint64 `json:"revision"`
	Payload    any    `json:"payload"`
}

func taskEvent(taskID string, event taskcontract.Event) sse.Event {
	return sse.Event{
		ID:   strconv.FormatUint(event.Seq, 10),
		Type: event.Type,
		Data: eventEnvelope{
			EventID:    strconv.FormatUint(event.Seq, 10),
			Type:       event.Type,
			ResourceID: taskID,
			Revision:   0,
			Payload:    event,
		},
	}
}

func chatEvent(conversationID string, event workspaceagent.Event) sse.Event {
	return sse.Event{
		ID:   strconv.FormatUint(event.Cursor, 10),
		Type: string(event.Type),
		Data: eventEnvelope{
			EventID:    strconv.FormatUint(event.Cursor, 10),
			Type:       string(event.Type),
			ResourceID: conversationID,
			Revision:   0,
			Payload:    event,
		},
	}
}

func requireGET(writer http.ResponseWriter, request *http.Request) bool {
	if request != nil && request.Method == http.MethodGet {
		return true
	}
	writer.Header().Set("Allow", http.MethodGet)
	response.Failure(writer, request, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method.not_allowed", Info: "Only GET is supported."})
	return false
}

func requiredQuery(writer http.ResponseWriter, request *http.Request, resourceField string) (decode.Values, bool) {
	values, err := decode.Query(request, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: resourceField, Required: true}}})
	if err != nil {
		invalidQuery(writer, request)
		return decode.Values{}, false
	}
	return values, true
}

func validIdentifier(value string) bool {
	return value != "" && strings.TrimSpace(value) == value
}

func authorizationFailure(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, authz.ErrUnauthenticated):
		response.Failure(writer, request, response.Fault{Status: http.StatusUnauthorized, Code: "auth.required", Info: "Authentication is required."})
	default:
		response.Failure(writer, request, response.Fault{Status: http.StatusForbidden, Code: "workspace.access.forbidden", Info: "You cannot access this workspace."})
	}
}

func invalidQuery(writer http.ResponseWriter, request *http.Request) {
	response.Failure(writer, request, response.Fault{Status: http.StatusBadRequest, Code: "request.query.invalid", Info: "Query parameters are invalid."})
}

func invalidCursor(writer http.ResponseWriter, request *http.Request) {
	response.Failure(writer, request, response.Fault{Status: http.StatusBadRequest, Code: "stream.cursor.invalid", Info: "Last-Event-ID must be a valid event cursor."})
}

func unavailable(writer http.ResponseWriter, request *http.Request, code, info string) {
	response.Failure(writer, request, response.Fault{Status: http.StatusServiceUnavailable, Code: code, Info: info})
}
