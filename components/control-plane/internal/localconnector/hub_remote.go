package localconnector

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

func (s *tunnelSession) registerSub(id string, cancel context.CancelFunc) {
	s.subsMu.Lock()
	if s.subs == nil {
		s.subs = map[string]context.CancelFunc{}
	}
	s.subs[id] = cancel
	s.subsMu.Unlock()
}

func (s *tunnelSession) cancelSub(id string) {
	s.subsMu.Lock()
	cancel, ok := s.subs[id]
	if ok {
		delete(s.subs, id)
	}
	s.subsMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (s *tunnelSession) cancelAllSubs() {
	s.subsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.subs))
	for id, cancel := range s.subs {
		if cancel != nil {
			cancels = append(cancels, cancel)
		}
		delete(s.subs, id)
	}
	s.subsMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (h *Hub) handleRemoteDeviceRPC(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) {
	switch frame.Method {
	case "remote.events.subscribe":
		h.handleRemoteEventsSubscribe(ctx, sess, svc, frame)
		return
	case "remote.events.unsubscribe":
		h.handleRemoteEventsUnsubscribe(ctx, sess, frame)
		return
	}
	raw, err := svc.HandleRemoteRPC(ctx, sess.userID, frame.Method, frame.Params)
	if err != nil {
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	logConnectorBestEffort(ctx, "write_remote_device_rpc_response", writeDetachedFrame(ctx, sess, Frame{
		Type:   "device_rpc_response",
		ID:     frame.ID,
		Result: raw,
	}))
}

func (h *Hub) handleRemoteEventsUnsubscribe(ctx context.Context, sess *tunnelSession, frame Frame) {
	var in struct {
		SubscriptionID string `json:"subscriptionId"`
	}
	if err := json.Unmarshal(frame.Params, &in); err != nil || strings.TrimSpace(in.SubscriptionID) == "" {
		writeDeviceRPCError(ctx, sess, frame.ID, &RPCError{Code: "invalid_request", Message: "subscriptionId is required"})
		return
	}
	sess.cancelSub(strings.TrimSpace(in.SubscriptionID))
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		Unsubscribed bool `json:"unsubscribed"`
	}{Unsubscribed: true})
}

func (h *Hub) handleRemoteEventsSubscribe(ctx context.Context, sess *tunnelSession, svc *Service, frame Frame) {
	subCtx, cancel := context.WithCancel(ctx)
	backlog, stream, cleanup, err := svc.SubscribeRemoteEvents(subCtx, sess.userID, frame.Params)
	if err != nil {
		cancel()
		writeDeviceRPCError(ctx, sess, frame.ID, mapDeviceRPCError(err))
		return
	}
	subID := fmt.Sprintf("sub-%d", h.seq.Add(1))
	sess.registerSub(subID, func() {
		cancel()
		if cleanup != nil {
			cleanup()
		}
	})
	if backlog == nil {
		backlog = []RemoteWorkspaceEvent{}
	}
	writeDeviceRPCJSON(ctx, sess, frame.ID, struct {
		SubscriptionID string                 `json:"subscriptionId"`
		Backlog        []RemoteWorkspaceEvent `json:"backlog"`
	}{
		SubscriptionID: subID,
		Backlog:        backlog,
	})
	go safego.Run("localconnector.remote_events_pump", func() {
		pumpRemoteEvents(ctx, sess, subID, subCtx, stream)
	})
}

func pumpRemoteEvents(ctx context.Context, sess *tunnelSession, subID string, subCtx context.Context, stream <-chan RemoteWorkspaceEvent) {
	defer sess.cancelSub(subID)
	for {
		select {
		case <-subCtx.Done():
			return
		case <-sess.closed:
			return
		case ev, ok := <-stream:
			if !ok {
				return
			}
			raw, marshalErr := json.Marshal(ev)
			if marshalErr != nil {
				continue
			}
			if writeErr := writeDetachedFrame(ctx, sess, Frame{
				Type:           "remote_event",
				SubscriptionID: subID,
				Event:          raw,
			}); writeErr != nil {
				return
			}
		}
	}
}

func writeDetachedFrame(ctx context.Context, sess *tunnelSession, frame Frame) error {
	writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelWrite()
	return sess.writeFrame(writeCtx, frame)
}
