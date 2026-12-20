package agentbridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/coder/websocket"
)

const maxMessageSize = 16 << 20

const StreamProtocolVersion = 1

type StreamHandshake struct {
	Version   int      `json:"version"`
	Role      string   `json:"role"`
	SessionID string   `json:"sessionId,omitempty"`
	Arguments []string `json:"arguments,omitempty"`
	CWD       string   `json:"cwd,omitempty"`
}

type StreamFrame struct {
	Stream   string `json:"stream"`
	Data     []byte `json:"data,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

// BridgeNDJSONWebSocket adapts the executable stdio contract used by Codex
// clients to a WebSocket-over-Unix endpoint owned by runner-controller. It has
// no policy or session state; those remain in the Runner gateway.
func BridgeNDJSONWebSocket(ctx context.Context, socketPath string, input io.Reader, output io.Writer) error {
	if !strings.HasPrefix(socketPath, "/") {
		return errors.New("agent bridge socket must be absolute")
	}
	transport := &http.Transport{DialContext: func(dialContext context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(dialContext, "unix", socketPath)
	}}
	defer transport.CloseIdleConnections()
	connection, response, err := websocket.Dial(ctx, "ws://fusion-agent/", &websocket.DialOptions{HTTPClient: safehttp.NewStreamingWithTransport(transport)})
	if response != nil && response.Body != nil {
		defer func() { _ = response.Body.Close() }()
	}
	if err != nil {
		if response != nil {
			return fmt.Errorf("attach agent gateway: HTTP %d: %w", response.StatusCode, err)
		}
		return fmt.Errorf("attach agent gateway: %w", err)
	}
	connection.SetReadLimit(maxMessageSize)
	defer connection.CloseNow()

	bridgeContext, cancel := context.WithCancel(ctx)
	defer cancel()
	errorsChannel := make(chan error, 2)
	var once sync.Once
	finish := func(result error) {
		once.Do(func() {
			errorsChannel <- result
			cancel()
		})
	}
	go safego.Run("agentbridge-gateway-stdin", func() {
		scanner := safeio.NewLineScanner(input, maxMessageSize)
		for scanner.Scan() {
			payload := append([]byte(nil), scanner.Bytes()...)
			if len(strings.TrimSpace(string(payload))) == 0 {
				continue
			}
			if err := connection.Write(bridgeContext, websocket.MessageText, payload); err != nil {
				finish(err)
				return
			}
		}
		finish(scanner.Err())
	})
	go safego.Run("agentbridge-gateway-ws-read", func() {
		for {
			messageType, payload, readErr := connection.Read(bridgeContext)
			if readErr != nil {
				finish(readErr)
				return
			}
			if messageType != websocket.MessageText {
				finish(errors.New("agent gateway returned a non-text message"))
				return
			}
			if _, writeErr := output.Write(append(payload, '\n')); writeErr != nil {
				finish(writeErr)
				return
			}
		}
	})

	result := <-errorsChannel
	if result == nil || errors.Is(result, context.Canceled) || websocket.CloseStatus(result) == websocket.StatusNormalClosure {
		return nil
	}
	return result
}

// BridgeClaudeStream adapts the Claude executable stdio contract to the
// Runner's framed Unix stream. The helper only multiplexes bytes; the Runner
// validates arguments, launches the real CLI and owns observer policy.
func BridgeClaudeStream(ctx context.Context, socketPath, role, sessionID, cwd string, arguments []string, input io.Reader, output, errorOutput io.Writer) (int, error) {
	if !strings.HasPrefix(socketPath, "/") || (role != "owner" && role != "observer") {
		return 1, errors.New("invalid Claude Agent bridge endpoint or role")
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return 1, fmt.Errorf("attach Claude Agent gateway: %w", err)
	}
	defer connection.Close()
	encoder := json.NewEncoder(connection)
	if err := encoder.Encode(StreamHandshake{Version: StreamProtocolVersion, Role: role, SessionID: sessionID, Arguments: append([]string(nil), arguments...), CWD: cwd}); err != nil {
		return 1, err
	}
	bridgeContext, cancel := context.WithCancel(ctx)
	defer cancel()
	errChannel := make(chan error, 2)
	go safego.Run("agentbridge-claude-stdin", func() {
		scanner := safeio.NewLineScanner(input, maxMessageSize)
		for scanner.Scan() {
			payload := append(append([]byte(nil), scanner.Bytes()...), '\n')
			if err := encoder.Encode(StreamFrame{Stream: "stdin", Data: payload}); err != nil {
				errChannel <- err
				return
			}
		}
		if err := scanner.Err(); err != nil {
			errChannel <- err
			return
		}
		_ = encoder.Encode(StreamFrame{Stream: "stdin_eof"})
	})
	go safego.Run("agentbridge-claude-socket-read", func() {
		decoder := json.NewDecoder(bufio.NewReaderSize(connection, 64<<10))
		for {
			var frame StreamFrame
			if err := decoder.Decode(&frame); err != nil {
				errChannel <- err
				return
			}
			switch frame.Stream {
			case "stdout":
				if _, err := output.Write(frame.Data); err != nil {
					errChannel <- err
					return
				}
			case "stderr":
				if _, err := errorOutput.Write(frame.Data); err != nil {
					errChannel <- err
					return
				}
			case "exit":
				if frame.ExitCode == nil {
					return
				}
				errChannel <- streamExit{code: *frame.ExitCode}
				return
			}
		}
	})
	select {
	case result := <-errChannel:
		var exit streamExit
		if errors.As(result, &exit) {
			return exit.code, nil
		}
		if role == "observer" && observerRevoked(result) {
			return 0, nil
		}
		return 1, result
	case <-bridgeContext.Done():
		return 1, bridgeContext.Err()
	}
}

// observerRevoked reports whether the Runner closed an observer stream. On
// Linux, a Unix socket closed with unread observer input resets the peer
// instead of sending EOF, so a reset or broken pipe is also a normal end.
func observerRevoked(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

type streamExit struct{ code int }

func (exit streamExit) Error() string {
	return fmt.Sprintf("Agent process exited with code %d", exit.code)
}
