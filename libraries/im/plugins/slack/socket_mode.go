package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/gorilla/websocket"
)

type socketEnvelope struct {
	EnvelopeID string          `json:"envelope_id"`
	Type       string          `json:"type"`
	Reason     string          `json:"reason,omitempty"`
	Payload    json.RawMessage `json:"payload"`
}

var socketFatalErrors = map[string]bool{
	"invalid_auth":     true,
	"not_authed":       true,
	"token_revoked":    true,
	"token_expired":    true,
	"account_inactive": true,
}

func (a *Adapter) runSocketMode(run context.Context) error {
	backoff := time.Second
	for {
		next, stop, err := a.stepSocketMode(run, backoff)
		if stop {
			return err
		}
		backoff = next
	}
}

func (a *Adapter) stepSocketMode(run context.Context, backoff time.Duration) (time.Duration, bool, error) {
	wsURL, err := a.openSocketURL(run)
	if isContextDone(run) {
		return 0, true, nil
	}
	if errors.Is(err, imgateway.ErrForbidden) {
		return 0, true, err
	}
	if err != nil {
		return a.retrySocket(run, backoff, err)
	}
	pumpErr := a.pumpSocket(run, wsURL)
	if isContextDone(run) {
		return 0, true, nil
	}
	if pumpErr == nil {
		a.notifyState(imgateway.StateReconnecting, nil)
		return time.Second, false, nil
	}
	return a.retrySocket(run, backoff, pumpErr)
}

func isContextDone(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

func (a *Adapter) retrySocket(run context.Context, backoff time.Duration, err error) (time.Duration, bool, error) {
	a.notifyState(imgateway.StateReconnecting, err)
	if !waitBackoff(run, backoff) {
		return 0, true, nil
	}
	return nextBackoff(backoff), false, nil
}

func (a *Adapter) openSocketURL(ctx context.Context) (string, error) {
	base := a.apiBase
	if base == "" {
		base = defaultAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"apps.connections.open", nil)
	if err != nil {
		return "", imgateway.ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.AppToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return "", imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	return a.parseSocketOpenResponse(resp)
}

func (a *Adapter) parseSocketOpenResponse(resp *http.Response) (string, error) {
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil {
		return "", imgateway.ErrUnavailable
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", imgateway.ErrForbidden
	}
	if resp.StatusCode != http.StatusOK {
		return "", imgateway.ErrUnavailable
	}
	var out struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return "", imgateway.ErrUnavailable
	}
	if !out.OK {
		if socketFatalErrors[strings.TrimSpace(out.Error)] {
			return "", imgateway.ErrForbidden
		}
		return "", imgateway.ErrUnavailable
	}
	if !a.validSocketURL(out.URL) {
		return "", imgateway.ErrUnavailable
	}
	return out.URL, nil
}

func (a *Adapter) validSocketURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Fragment != "" {
		return false
	}
	if a.allowCustomWSHost {
		return u.Scheme == "ws" || u.Scheme == "wss"
	}
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "wss" && (host == "slack.com" || strings.HasSuffix(host, ".slack.com")) && (u.Port() == "" || u.Port() == "443")
}

func (a *Adapter) pumpSocket(run context.Context, wsURL string) error {
	dial := a.dial
	if dial == nil {
		dial = defaultDialWS
	}
	conn, err := dial(run, wsURL)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	conn.SetReadLimit(maxBody)
	if err := a.attachSocketConn(run, conn); err != nil {
		_ = conn.Close()
		return err
	}
	defer a.detachSocketConn(conn)
	stopClose := context.AfterFunc(run, func() { _ = conn.Close() })
	defer stopClose()
	a.notifyState(imgateway.StateConnected, nil)
	return a.readSocketLoop(run, conn)
}

func (a *Adapter) attachSocketConn(ctx context.Context, conn *websocket.Conn) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || ctx.Err() != nil {
		return imgateway.ErrForbidden
	}
	a.conn = conn
	a.ready = true
	return nil
}

func (a *Adapter) detachSocketConn(conn *websocket.Conn) {
	a.mu.Lock()
	if a.conn == conn {
		a.conn = nil
		a.ready = false
	}
	a.mu.Unlock()
	_ = conn.Close()
}

func (a *Adapter) readSocketLoop(run context.Context, conn *websocket.Conn) error {
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return imgateway.ErrUnavailable
		}
		var env socketEnvelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		disconnect, err := a.handleSocketEnvelope(run, conn, env)
		if err != nil {
			return err
		}
		if disconnect {
			return nil
		}
	}
}

func (a *Adapter) handleSocketEnvelope(ctx context.Context, conn *websocket.Conn, env socketEnvelope) (bool, error) {
	switch env.Type {
	case "hello":
		return false, nil
	case "disconnect":
		return true, nil
	case "events_api":
		_, _, status := a.handleEventPayload(ctx, env.Payload)
		if status >= http.StatusInternalServerError {
			return false, nil
		}
		return false, a.ackSocket(conn, env.EnvelopeID)
	case "interactive":
		status := a.handleInteractiveJSON(ctx, env.Payload)
		if status >= http.StatusInternalServerError {
			return false, nil
		}
		return false, a.ackSocket(conn, env.EnvelopeID)
	default:
		return false, a.ackSocket(conn, env.EnvelopeID)
	}
}

func (a *Adapter) ackSocket(conn *websocket.Conn, envelopeID string) error {
	if strings.TrimSpace(envelopeID) == "" {
		return nil
	}
	a.wsWriteMu.Lock()
	defer a.wsWriteMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(socketWriteWait)); err != nil {
		return imgateway.ErrUnavailable
	}
	if err := conn.WriteJSON(map[string]string{"envelope_id": envelopeID}); err != nil {
		return imgateway.ErrUnavailable
	}
	return nil
}

func (a *Adapter) notifyState(state string, err error) {
	if a.cfg.OnState != nil {
		a.cfg.OnState(state, err)
	}
}

func nextBackoff(cur time.Duration) time.Duration {
	if cur >= 5*time.Second {
		return 5 * time.Second
	}
	next := cur * 2
	if next > 5*time.Second {
		return 5 * time.Second
	}
	return next
}

func waitBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
