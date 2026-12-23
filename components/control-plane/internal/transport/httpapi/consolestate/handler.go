// Package consolestate 提供控制台状态失效流，业务正文仍经各领域 Query API 读取。
package consolestate

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

// SubscribeFunc 必须先注册监听再返回完整 Initial，关闭函数释放共享订阅名额。
type SubscribeFunc func(context.Context, notification.Scope) (notification.Snapshot, <-chan notification.Update, func(), error)

// Config 的 Revalidate 同时重验 session 和当前主体权限；失败后不得继续输出缓存水位。
type AuthzNotice struct {
	UserIDs     []string
	WorkspaceID string
}

type AuthzHub struct {
	mu   sync.RWMutex
	subs map[chan AuthzNotice]struct{}
}

func NewAuthzHub() *AuthzHub {
	return &AuthzHub{subs: make(map[chan AuthzNotice]struct{})}
}

func (h *AuthzHub) Subscribe() (<-chan AuthzNotice, func()) {
	ch := make(chan AuthzNotice, 8)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *AuthzHub) Publish(userIDs []string, workspaceID string) {
	notice := AuthzNotice{UserIDs: slices.Clone(userIDs), WorkspaceID: workspaceID}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- notice:
		default:
		}
	}
}

type Config struct {
	Subscribe      SubscribeFunc
	SubscribeAuthz func() (<-chan AuthzNotice, func())
	Revalidate     func(context.Context, *http.Request) (iam.Principal, bool)
	Heartbeat      time.Duration
	Lifetime       time.Duration
}

// Handler 只分发已授权的完整版本向量；没有订阅日志重放或业务写操作。
type Handler struct{ config Config }

// New 创建有界通知连接；零值时每15秒重验身份、55秒主动结束使Cookie重新认证。
func New(config Config) *Handler {
	if config.Heartbeat <= 0 {
		config.Heartbeat = 15 * time.Second
	}
	if config.Lifetime <= 0 {
		config.Lifetime = 55 * time.Second
	}
	return &Handler{config: config}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	scope, previous, ok := h.prepare(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Lifetime)
	defer cancel()
	initial, updates, closeSubscription, err := h.config.Subscribe(ctx, scope)
	if err != nil {
		failure(w, r, err)
		return
	}
	defer closeSubscription()
	if !h.authorized(ctx, r, scope) {
		failure(w, r, notification.ErrForbidden)
		return
	}
	stream := stateWriter{writer: w, stream: sse.Begin(w), scope: scope}
	if stream.snapshot("state.ready", initial, changedTopics(previous, scope, initial)) != nil {
		return
	}
	var authzCh <-chan AuthzNotice
	if h.config.SubscribeAuthz != nil {
		ch, closeAuthz := h.config.SubscribeAuthz()
		defer closeAuthz()
		authzCh = ch
	}
	h.follow(ctx, r, stream, initial, updates, authzCh)
}

func (h *Handler) prepare(w http.ResponseWriter, r *http.Request) (notification.Scope, *checkpoint, bool) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return notification.Scope{}, nil, false
	}
	values := r.URL.Query()
	workspace := values.Get("workspaceId")
	if !validWorkspaceQuery(values) {
		failure(w, r, errCheckpoint)
		return notification.Scope{}, nil, false
	}
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil || principal.IsService() {
		failure(w, r, notification.ErrForbidden)
		return notification.Scope{}, nil, false
	}
	previous, err := decodeCheckpoint(r.Header.Get("Last-Event-ID"))
	if err != nil || len(r.Header.Values("Last-Event-ID")) > 1 {
		failure(w, r, errCheckpoint)
		return notification.Scope{}, nil, false
	}
	if h.config.Subscribe == nil || h.config.Revalidate == nil {
		failure(w, r, notification.ErrClosed)
		return notification.Scope{}, nil, false
	}
	return notification.Scope{UserID: principal.SubjectID, WorkspaceID: workspace}, previous, true
}

func validWorkspaceQuery(values url.Values) bool {
	workspace := values.Get("workspaceId")
	return len(values) == 1 && len(values["workspaceId"]) == 1 && workspace != "" && len(workspace) <= 200 && !strings.ContainsAny(workspace, "/\\\n\r\x00")
}

func (h *Handler) authorized(ctx context.Context, r *http.Request, scope notification.Scope) bool {
	principal, ok := h.config.Revalidate(ctx, r)
	return ok && principal.SubjectID == scope.UserID && !principal.IsService() && principal.CanAccessWorkspace(scope.WorkspaceID)
}

func (h *Handler) follow(ctx context.Context, r *http.Request, stream stateWriter, previous notification.Snapshot, updates <-chan notification.Update, authzCh <-chan AuthzNotice) {
	ticker := time.NewTicker(h.config.Heartbeat)
	defer ticker.Stop()
	for h.followStep(ctx, r, stream, &previous, updates, &authzCh, ticker.C) {
	}
}

func (h *Handler) followStep(ctx context.Context, r *http.Request, stream stateWriter, previous *notification.Snapshot, updates <-chan notification.Update, authzCh *<-chan AuthzNotice, ticks <-chan time.Time) bool {
	select {
	case <-ctx.Done():
		return false
	case <-ticks:
		return h.keepAlive(ctx, r, stream, *previous)
	case notice, open := <-*authzCh:
		if !open {
			*authzCh = nil
			return true
		}
		return h.handleAuthzNotice(ctx, r, stream, *previous, notice)
	case update, open := <-updates:
		if !open || !h.sendUpdate(ctx, r, stream, *previous, update) {
			return false
		}
		*previous = update.Snapshot
		return true
	}
}

func (h *Handler) handleAuthzNotice(ctx context.Context, r *http.Request, stream stateWriter, previous notification.Snapshot, notice AuthzNotice) bool {
	if !matchesAuthzNotice(stream.scope, notice) {
		return true
	}
	if !h.authorized(ctx, r, stream.scope) {
		_ = stream.snapshot("state.access-revoked", previous, nil)
		return false
	}
	return stream.snapshot("state.resync", previous, []string{"auth.permissions"}) == nil
}

func matchesAuthzNotice(scope notification.Scope, notice AuthzNotice) bool {
	userMatch := len(notice.UserIDs) == 0 || slices.Contains(notice.UserIDs, scope.UserID)
	wsMatch := notice.WorkspaceID == "" || notice.WorkspaceID == scope.WorkspaceID
	return userMatch && wsMatch
}

func (h *Handler) keepAlive(ctx context.Context, r *http.Request, stream stateWriter, previous notification.Snapshot) bool {
	if !h.authorized(ctx, r, stream.scope) {
		_ = stream.snapshot("state.access-revoked", previous, nil)
		return false
	}
	return stream.heartbeat() == nil
}

func (h *Handler) sendUpdate(ctx context.Context, r *http.Request, stream stateWriter, previous notification.Snapshot, update notification.Update) bool {
	if update.Err != nil {
		if errors.Is(update.Err, notification.ErrForbidden) {
			_ = stream.snapshot("state.access-revoked", previous, nil)
		}
		return false
	}
	if !h.authorized(ctx, r, stream.scope) {
		_ = stream.snapshot("state.access-revoked", previous, nil)
		return false
	}
	return stream.update(previous, update.Snapshot) == nil
}

type stateWriter struct {
	writer http.ResponseWriter
	stream *sse.Writer
	scope  notification.Scope
}

func (s stateWriter) update(previous, next notification.Snapshot) error {
	old := &checkpoint{s.scope.UserID, s.scope.WorkspaceID, previous.Epoch, previous.Versions}
	topics := changedTopics(old, s.scope, next)
	if len(topics) > 0 {
		return s.snapshot("state.resync", next, topics)
	}
	if previous.ConfigEpoch != next.ConfigEpoch || !reflect.DeepEqual(previous.Modes, next.Modes) {
		return s.snapshot("state.mode", next, nil)
	}
	return nil
}

type stateSSEPayload struct {
	Epoch       string            `json:"epoch"`
	ConfigEpoch string            `json:"configEpoch"`
	Versions    map[string]string `json:"versions"`
	Modes       map[string]string `json:"modes"`
	Topics      []string          `json:"topics"`
}

type stateSSEEnvelope struct {
	EventID    string          `json:"eventId"`
	Type       string          `json:"type"`
	ResourceID string          `json:"resourceId"`
	Revision   string          `json:"revision"`
	Payload    stateSSEPayload `json:"payload"`
}

func (s stateWriter) snapshot(kind string, value notification.Snapshot, topics []string) error {
	_ = http.NewResponseController(s.writer).SetWriteDeadline(time.Now().Add(5 * time.Second))
	id := encodeCheckpoint(s.scope, value)
	return s.stream.Event(sse.Event{ID: id, Type: kind, Data: stateSSEEnvelope{
		EventID:    id,
		Type:       kind,
		ResourceID: "workspace:" + s.scope.WorkspaceID,
		Revision:   "0",
		Payload: stateSSEPayload{
			Epoch:       value.Epoch,
			ConfigEpoch: value.ConfigEpoch,
			Versions:    value.Versions,
			Modes:       value.Modes,
			Topics:      nonNilTopics(topics),
		},
	}})
}

func nonNilTopics(topics []string) []string {
	if topics == nil {
		return []string{}
	}
	return topics
}

func (s stateWriter) heartbeat() error {
	_ = http.NewResponseController(s.writer).SetWriteDeadline(time.Now().Add(5 * time.Second))
	return s.stream.Heartbeat()
}

func failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusServiceUnavailable, "console.state.unavailable"
	if errors.Is(err, errCheckpoint) {
		status, code = http.StatusBadRequest, "console.state.invalid"
	} else if errors.Is(err, notification.ErrForbidden) {
		status, code = http.StatusForbidden, "console.state.forbidden"
	}
	response.Failure(w, r, response.Fault{Status: status, Code: code})
}
