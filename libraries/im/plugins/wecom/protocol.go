package wecom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

type frame struct {
	Command string `json:"cmd,omitempty"`
	Headers struct {
		RequestID string `json:"req_id"`
	} `json:"headers"`
	Body      json.RawMessage `json:"body,omitempty"`
	ErrorCode *int            `json:"errcode,omitempty"`
}
type response struct{ code *int }

// request 等待供应商明确回传 errcode=0；超时的发送结果未知，不能在此重发。
func (a *Adapter) request(ctx context.Context, command string, body any) error {
	_, err := a.requestWithReceipt(ctx, command, body)
	return err
}

func (a *Adapter) requestWithReceipt(ctx context.Context, command string, body any) (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", imgateway.ErrUnavailable
	}
	requestID := hex.EncodeToString(id[:])
	f := frame{Command: command}
	f.Headers.RequestID = requestID
	if body != nil {
		var err error
		f.Body, err = json.Marshal(body)
		if err != nil {
			return "", imgateway.ErrInvalid
		}
	}
	ch := make(chan response, 1)
	a.mu.Lock()
	if a.closed || a.conn == nil {
		a.mu.Unlock()
		return "", imgateway.ErrUnavailable
	}
	a.pending[requestID] = ch
	conn := a.conn
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.pending, requestID); a.mu.Unlock() }()
	a.writeMu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(a.ackTimeout))
	err := conn.WriteJSON(f)
	a.writeMu.Unlock()
	if err != nil {
		return "", imgateway.ErrUnavailable
	}
	if err := a.awaitResponse(ctx, ch); err != nil {
		return "", err
	}
	return requestID, nil
}

func (a *Adapter) awaitResponse(ctx context.Context, ch <-chan response) error {
	timer := time.NewTimer(a.ackTimeout)
	defer timer.Stop()
	select {
	case result := <-ch:
		if result.code == nil || *result.code != 0 {
			return imgateway.ErrUnavailable
		}
		return nil
	case <-timer.C:
		return imgateway.ErrUnavailable
	case <-a.disconnected:
		return imgateway.ErrUnavailable
	case <-ctx.Done():
		return imgateway.ErrUnavailable
	}
}

func (a *Adapter) readLoop(ctx context.Context, conn *websocket.Conn, events chan<- frame) error {
	for {
		var f frame
		if err := conn.ReadJSON(&f); err != nil {
			return imgateway.ErrUnavailable
		}
		if f.Command == "aibot_msg_callback" || f.Command == "aibot_event_callback" && a.cfg.RoleSetup != nil {
			select {
			case events <- f:
			case <-ctx.Done():
				return nil
			default:
				return imgateway.ErrUnavailable
			}
			continue
		}
		if f.Command == "aibot_event_callback" {
			continue
		}
		a.mu.Lock()
		ch := a.pending[f.Headers.RequestID]
		a.mu.Unlock()
		if ch != nil {
			select {
			case ch <- response{code: f.ErrorCode}:
			default:
			}
		}
	}
}
