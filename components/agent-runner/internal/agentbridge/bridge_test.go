package agentbridge

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestBridgeNDJSONWebSocketRelaysOneConnectionWithoutOwningSessionState(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "dab-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socketPath := filepath.Join(root, "agent.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, acceptErr := websocket.Accept(writer, request, nil)
		if acceptErr != nil {
			return
		}
		messageType, payload, readErr := connection.Read(request.Context())
		if readErr == nil {
			_ = connection.Write(request.Context(), messageType, payload)
		}
		_ = connection.Close(websocket.StatusNormalClosure, "fixture complete")
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- BridgeNDJSONWebSocket(ctx, socketPath, inputReader, outputWriter) }()
	request := `{"jsonrpc":"2.0","id":1,"method":"initialize"}`
	if _, err := inputWriter.Write([]byte(request + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(outputReader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if line != request+"\n" {
		t.Fatalf("bridge output = %q", line)
	}
	_ = inputWriter.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBridgeClaudeStreamEndsObserverWhenRunnerClosesWithUnreadInput(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "dab-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socketPath := filepath.Join(root, "observer.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		// Read one byte so that the rest of the handshake stays unread when
		// the Runner revokes the observer. Linux then resets the peer.
		_, _ = connection.Read(make([]byte, 1))
		_ = connection.Close()
	}()
	input, inputWriter := io.Pipe()
	t.Cleanup(func() { _ = inputWriter.Close() })
	result := make(chan error, 1)
	go func() {
		_, bridgeErr := BridgeClaudeStream(t.Context(), socketPath, "observer", "session", root, nil, input, io.Discard, io.Discard)
		result <- bridgeErr
	}()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("revoked observer bridge error = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("observer bridge did not end after the Runner closed the stream")
	}
}
