package localconnector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

type Frame struct {
	Type           string                `json:"type"`
	ID             string                `json:"id,omitempty"`
	Method         string                `json:"method,omitempty"`
	Params         json.RawMessage       `json:"params,omitempty"`
	Result         json.RawMessage       `json:"result,omitempty"`
	Error          *RPCError             `json:"error,omitempty"`
	Dirs           []DispatchedDirectory `json:"directories,omitempty"`
	Revision       uint64                `json:"revision,omitempty"`
	SubscriptionID string                `json:"subscriptionId,omitempty"`
	Event          json.RawMessage       `json:"event,omitempty"`
}

type tunnelSession struct {
	userID  string
	conn    *websocket.Conn
	writeMu sync.Mutex
	pendMu  sync.Mutex
	pending map[string]chan Frame
	subsMu  sync.Mutex
	subs    map[string]context.CancelFunc
	closed  chan struct{}
}

func (s *tunnelSession) writeFrame(ctx context.Context, frame Frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return wsjson.Write(ctx, s.conn, frame)
}

func (s *tunnelSession) failAllPending() {
	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	for id, ch := range s.pending {
		ch <- Frame{Type: "rpc_response", ID: id, Error: &RPCError{Code: "offline", Message: "connector disconnected"}}
		delete(s.pending, id)
	}
}

type Hub struct {
	mu       sync.RWMutex
	sessions map[string]*tunnelSession
	seq      atomic.Uint64

	notifyMu sync.Mutex
	waiters  map[string]map[chan struct{}]struct{}
}

func NewHub() *Hub {
	return &Hub{
		sessions: map[string]*tunnelSession{},
		waiters:  map[string]map[chan struct{}]struct{}{},
	}
}

// SubscribeUser 订阅指定用户的隧道上线、作业心跳与重连对账唤醒信号。
func (h *Hub) SubscribeUser(userID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.notifyMu.Lock()
	if h.waiters == nil {
		h.waiters = map[string]map[chan struct{}]struct{}{}
	}
	set := h.waiters[userID]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		h.waiters[userID] = set
	}
	set[ch] = struct{}{}
	h.notifyMu.Unlock()
	return ch, func() {
		h.notifyMu.Lock()
		if set := h.waiters[userID]; set != nil {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.waiters, userID)
			}
		}
		h.notifyMu.Unlock()
	}
}

// NotifyUser 唤醒正在等待该用户本机隧道或作业状态更新的协程。
func (h *Hub) NotifyUser(userID string) {
	h.notifyMu.Lock()
	set := h.waiters[userID]
	targets := make([]chan struct{}, 0, len(set))
	for ch := range set {
		targets = append(targets, ch)
	}
	h.notifyMu.Unlock()
	for _, ch := range targets {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) IsOnline(userID string) bool {
	h.mu.RLock()
	_, ok := h.sessions[userID]
	h.mu.RUnlock()
	return ok
}

func (h *Hub) register(userID string, conn *websocket.Conn) (*tunnelSession, *tunnelSession) {
	sess := &tunnelSession{
		userID:  userID,
		conn:    conn,
		pending: map[string]chan Frame{},
		subs:    map[string]context.CancelFunc{},
		closed:  make(chan struct{}),
	}
	h.mu.Lock()
	prev := h.sessions[userID]
	h.sessions[userID] = sess
	h.mu.Unlock()
	return sess, prev
}

func (h *Hub) unregister(userID string, sess *tunnelSession) {
	h.mu.Lock()
	if current, ok := h.sessions[userID]; ok && current == sess {
		delete(h.sessions, userID)
	}
	h.mu.Unlock()
	sess.cancelAllSubs()
	sess.failAllPending()
	close(sess.closed)
	h.NotifyUser(userID)
}

func (h *Hub) Disconnect(userID, reason string) {
	h.mu.Lock()
	sess := h.sessions[userID]
	delete(h.sessions, userID)
	h.mu.Unlock()
	if sess != nil {
		logConnectorWarn("disconnect_close", sess.conn.Close(websocket.StatusPolicyViolation, reason))
		sess.failAllPending()
	}
	h.NotifyUser(userID)
}

func (h *Hub) PushWorkspaces(ctx context.Context, userID string, dirs []DispatchedDirectory, revision uint64) error {
	h.mu.RLock()
	sess := h.sessions[userID]
	h.mu.RUnlock()
	if sess == nil {
		return nil
	}
	return sess.writeFrame(ctx, Frame{Type: "workspaces_sync", Dirs: dirs, Revision: revision})
}

func (h *Hub) CallDevice(ctx context.Context, userID, method string, params any) (json.RawMessage, error) {
	h.mu.RLock()
	sess := h.sessions[userID]
	h.mu.RUnlock()
	if sess == nil {
		return nil, ErrOffline
	}
	rawParams, err := marshalOptionalParams(params)
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("rpc-%d", h.seq.Add(1))
	ch := make(chan Frame, 1)
	sess.pendMu.Lock()
	sess.pending[id] = ch
	sess.pendMu.Unlock()
	defer removePending(sess, id)

	// Avoid tying shared tunnel frame writes directly to a caller ctx: in coder/websocket,
	// a cancelled write ctx tears down the entire underlying WebSocket connection.
	writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	err = sess.writeFrame(writeCtx, Frame{Type: "rpc_request", ID: id, Method: method, Params: rawParams})
	cancelWrite()
	if err != nil {
		return nil, ErrOffline
	}
	select {
	case resp := <-ch:
		return decodeRPCResponse(resp)
	case <-sess.closed:
		return nil, ErrOffline
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func marshalOptionalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return json.RawMessage("{}"), nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func removePending(sess *tunnelSession, id string) {
	sess.pendMu.Lock()
	delete(sess.pending, id)
	sess.pendMu.Unlock()
}

func decodeRPCResponse(resp Frame) (json.RawMessage, error) {
	if resp.Error == nil {
		return resp.Result, nil
	}
	switch resp.Error.Code {
	case "headless_environment":
		return nil, ErrHeadlessEnvironment
	case "forbidden_directory":
		return nil, ErrForbiddenDirectory
	case "offline":
		return nil, ErrOffline
	case "job_conflict":
		return nil, ErrJobConflict
	case "not_found":
		return nil, ErrJobNotFound
	case "unsupported_method":
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedMethod, resp.Error.Message)
	default:
		return nil, resp.Error
	}
}

func (h *Hub) ServeTunnel(w http.ResponseWriter, r *http.Request, svc *Service) {
	binding, statusCode, reason := svc.authenticateTunnelRequest(r.Context(), r.Header.Get("Authorization"))
	if statusCode != http.StatusOK {
		http.Error(w, reason, statusCode)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(4 << 20)
	sess, prev := h.register(binding.UserID, conn)
	if prev != nil {
		logConnectorBestEffort(r.Context(), "close_superseded_session", prev.conn.Close(websocket.StatusNormalClosure, "superseded by new connector session"))
	}
	defer h.unregister(binding.UserID, sess)
	connCtx := r.Context()
	defer func() {
		clearCtx := context.WithoutCancel(connCtx)
		logConnectorBestEffort(clearCtx, "clear_presence", svc.repo.UpdatePresence(clearCtx, binding.UserID, false, svc.now()))
	}()

	logConnectorBestEffort(connCtx, "set_presence", svc.repo.UpdatePresence(connCtx, binding.UserID, true, svc.now()))
	logConnectorBestEffort(connCtx, "write_workspaces_sync", sess.writeFrame(connCtx, Frame{Type: "workspaces_sync", Dirs: binding.DispatchedDirectories, Revision: binding.Revision}))
	h.NotifyUser(binding.UserID)
	h.readLoop(connCtx, sess, svc)
}

func (h *Hub) readLoop(ctx context.Context, sess *tunnelSession, svc *Service) {
	for {
		var frame Frame
		if err := wsjson.Read(ctx, sess.conn, &frame); err != nil {
			if !errors.Is(err, context.Canceled) {
				logConnectorBestEffort(ctx, "close_read_error", sess.conn.CloseNow())
			}
			return
		}
		switch frame.Type {
		case "heartbeat":
			// 仅刷新在线时间戳，绝不触发 Pod runtime-activity 或唤醒操作，保障休眠不受阻。
			logConnectorBestEffort(ctx, "heartbeat_presence", svc.repo.UpdatePresence(ctx, sess.userID, true, svc.now()))
		case "rpc_response":
			deliverRPCResponse(sess, frame)
		case "device_rpc_request":
			if h.handleDeviceRPC(ctx, sess, svc, frame) {
				return
			}
		}
	}
}

func deliverRPCResponse(sess *tunnelSession, frame Frame) {
	sess.pendMu.Lock()
	ch, ok := sess.pending[frame.ID]
	if ok {
		delete(sess.pending, frame.ID)
	}
	sess.pendMu.Unlock()
	if ok {
		ch <- frame
	}
}

func (h *Hub) handleDeviceRPC(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) bool {
	if strings.HasPrefix(frame.Method, "remote.") {
		go safego.Run("localconnector.remote_rpc", func() {
			h.handleRemoteDeviceRPC(ctx, sess, svc, frame)
		})
		return false
	}
	switch frame.Method {
	case "workspaces.save":
		return h.handleDeviceSaveWorkspaces(ctx, sess, svc, frame)
	case "device.unpair":
		return h.handleDeviceUnpair(ctx, sess, svc, frame)
	case "job.update":
		return h.handleDeviceJobUpdate(ctx, sess, svc, frame)
	case "job.sync":
		return h.handleDeviceJobSync(ctx, sess, svc, frame)
	default:
		writeDeviceRPCError(ctx, sess, frame.ID, &RPCError{Code: "unsupported_method", Message: frame.Method})
		return false
	}
}

func (h *Hub) handleDeviceJobUpdate(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) bool {
	var payload JobStatusPayload
	if err := json.Unmarshal(frame.Params, &payload); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, &RPCError{Code: "invalid_request", Message: err.Error()})
		return false
	}
	if err := svc.HandleDeviceJobUpdate(ctx, sess.userID, payload); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return false
	}
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		OK bool `json:"ok"`
	}{OK: true})
	return false
}

func (h *Hub) handleDeviceJobSync(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) bool {
	var in struct {
		Jobs []JobStatusPayload `json:"jobs"`
	}
	if err := json.Unmarshal(frame.Params, &in); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, &RPCError{Code: "invalid_request", Message: err.Error()})
		return false
	}
	if err := svc.HandleDeviceJobSync(ctx, sess.userID, in.Jobs); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return false
	}
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		OK bool `json:"ok"`
	}{OK: true})
	return false
}

func (h *Hub) handleDeviceSaveWorkspaces(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) bool {
	var in struct {
		ExpectedRevision uint64                `json:"expectedRevision"`
		Directories      []DispatchedDirectory `json:"directories"`
	}
	if err := json.Unmarshal(frame.Params, &in); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, &RPCError{Code: "invalid_request", Message: err.Error()})
		return false
	}
	status, err := svc.SaveWorkspaces(ctx, sess.userID, in.ExpectedRevision, in.Directories)
	if err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return false
	}
	dirs := status.DispatchedDirectories
	if dirs == nil {
		dirs = []DispatchedDirectory{}
	}
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		Revision    uint64                `json:"revision"`
		Directories []DispatchedDirectory `json:"directories"`
	}{
		Revision:    status.Revision,
		Directories: dirs,
	})
	return false
}

func (h *Hub) handleDeviceUnpair(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) bool {
	if err := svc.repo.DeleteBinding(ctx, sess.userID); err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return false
	}
	logConnectorBestEffort(ctx, "clear_import_staging", svc.repo.ClearImportStaging(ctx, sess.userID))
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		Unpaired bool `json:"unpaired"`
	}{Unpaired: true})
	logConnectorBestEffort(ctx, "close_unpaired_session", sess.conn.Close(websocket.StatusPolicyViolation, "unpaired by device"))
	return true
}

func writeDeviceRPCJSON(ctx context.Context, sess *tunnelSession, id string, payload any) {
	res, err := json.Marshal(payload)
	if err != nil {
		writeDeviceRPCError(ctx, sess, id, &RPCError{Code: "encode_failed", Message: err.Error()})
		return
	}
	logConnectorBestEffort(ctx, "write_device_rpc_response", writeDetachedFrame(ctx, sess, Frame{Type: "device_rpc_response", ID: id, Result: res}))
}

func writeDeviceRPCError(ctx context.Context, sess *tunnelSession, id string, rpcErr *RPCError) {
	logConnectorBestEffort(ctx, "write_device_rpc_error", writeDetachedFrame(ctx, sess, Frame{Type: "device_rpc_response", ID: id, Error: rpcErr}))
}

func logConnectorBestEffort(ctx context.Context, op string, err error) {
	if err != nil {
		slog.WarnContext(ctx, "localconnector best-effort operation failed", "op", op, "error", err)
	}
}

func logConnectorWarn(op string, err error) {
	if err != nil {
		slog.Warn("localconnector best-effort operation failed", "op", op, "error", err)
	}
}

func mapDeviceRPCError(err error) *RPCError {
	switch {
	case errors.Is(err, ErrInvalid):
		return &RPCError{Code: "invalid_request", Message: err.Error()}
	case errors.Is(err, ErrRevisionConflict):
		return &RPCError{Code: "revision_conflict", Message: err.Error()}
	case errors.Is(err, ErrForbiddenDirectory):
		return &RPCError{Code: "forbidden_directory", Message: err.Error()}
	case errors.Is(err, ErrWorkstationMutuallyExcl):
		return &RPCError{Code: "disabled_workstation", Message: err.Error()}
	case errors.Is(err, ErrUnsupportedMethod):
		return &RPCError{Code: "unsupported_method", Message: err.Error()}
	case errors.Is(err, ErrRemoteBridgeUnavailable), errors.Is(err, ErrUnavailable):
		return &RPCError{Code: "unavailable", Message: err.Error()}
	case errors.Is(err, ErrRemoteForbidden):
		return &RPCError{Code: "forbidden", Message: err.Error()}
	case errors.Is(err, ErrRemoteConflict):
		return &RPCError{Code: "conflict", Message: err.Error()}
	case errors.Is(err, ErrNotFound):
		return &RPCError{Code: "not_found", Message: err.Error()}
	default:
		return &RPCError{Code: "failed", Message: err.Error()}
	}
}
