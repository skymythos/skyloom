package acp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"
)

type backpressurePeer struct {
	input *io.PipeWriter
	wire  *inboundBarrierTestWire
	conn  *Connection
}

func newBackpressurePeer(t *testing.T, handler MethodHandler, opts connectionOptions) *backpressurePeer {
	t.Helper()

	inputR, inputW := io.Pipe()
	peer := &backpressurePeer{
		input: inputW,
		wire:  newInboundBarrierTestWire(),
	}
	peer.conn = newConnectionWithOptions(handler, peer.wire, inputR, opts)
	peer.conn.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))

	t.Cleanup(func() {
		_ = inputW.Close()
		_ = inputR.Close()
	})
	return peer
}

func (p *backpressurePeer) trySend(message any) error {
	return p.trySendWithTimeout(message, 2*time.Second)
}

func (p *backpressurePeer) trySendWithTimeout(message any, timeout time.Duration) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	done := make(chan error, 1)
	go func() {
		_, writeErr := p.input.Write(payload)
		done <- writeErr
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return errors.New("timed out writing to connection input")
	}
}

func (p *backpressurePeer) send(t *testing.T, message any) {
	t.Helper()
	if err := p.trySend(message); err != nil {
		t.Fatalf("send message: %v", err)
	}
}

func (p *backpressurePeer) notification(t *testing.T, method string, params any) {
	t.Helper()
	p.send(t, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (p *backpressurePeer) request(t *testing.T, id string, method string) {
	t.Helper()
	p.send(t, map[string]any{"jsonrpc": "2.0", "id": id, "method": method})
}

func (p *backpressurePeer) readMessage(t *testing.T) map[string]any {
	t.Helper()

	select {
	case raw := <-p.wire.messages:
		var message map[string]any
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatalf("unmarshal outbound message: %v", err)
		}
		return message
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for outbound message")
		return nil
	}
}

func (p *backpressurePeer) waitInflight(t *testing.T, id string) {
	t.Helper()

	idBytes, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}

	waitForBackpressureCondition(t, 2*time.Second, "request to become inflight", func() bool {
		p.conn.mu.Lock()
		_, ok := p.conn.inflight[string(idBytes)]
		p.conn.mu.Unlock()
		return ok
	})
}

func waitForBackpressureCondition(t *testing.T, timeout time.Duration, what string, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	if condition() {
		return
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitForSpoolActive(t *testing.T, c *Connection) {
	t.Helper()

	waitForBackpressureCondition(t, 2*time.Second, "notification spool to become active", func() bool {
		c.notifyMu.Lock()
		defer c.notifyMu.Unlock()
		return c.queue.spoolActive && c.queue.spool != nil && c.queue.spool.pendingRecords > 0
	})
}

func spoolSnapshot(c *Connection) (path string, pendingBytes int64, pendingRecords int) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	if c.queue.spool == nil {
		return "", 0, 0
	}
	return c.queue.spool.path, c.queue.spool.pendingBytes, c.queue.spool.pendingRecords
}

func enqueuedNotifications(c *Connection) uint64 {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	return c.lastEnqueuedNotificationSeq
}

func TestConnectionNotificationBurstSpillsToDiskWithoutDisconnect(t *testing.T) {
	const extra = 512
	normalCount := defaultMaxQueuedNotifications + extra
	totalCount := normalCount + 1 // final session/cancel must not be dropped

	var (
		mu      sync.Mutex
		seqs    []int
		methods []string
	)

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseFirst) }) })

	peer := newBackpressurePeer(t, func(_ context.Context, method string, params json.RawMessage) (any, *RequestError) {
		switch method {
		case "test/notify":
			var p struct {
				Seq int `json:"seq"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, NewInvalidParams(map[string]any{"error": err.Error()})
			}
			mu.Lock()
			seqs = append(seqs, p.Seq)
			methods = append(methods, method)
			mu.Unlock()
			if p.Seq == 0 {
				close(firstStarted)
				<-releaseFirst
			}
		case AgentMethodSessionCancel:
			mu.Lock()
			methods = append(methods, method)
			mu.Unlock()
		}
		return nil, nil
	}, defaultConnectionOptions())

	peer.notification(t, "test/notify", map[string]any{"seq": 0})
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first notification handler")
	}

	// The first handler is blocked, so these notifications fill memory and then
	// spill to disk. The writes must keep succeeding without a disconnect.
	for i := 1; i < normalCount; i++ {
		peer.notification(t, "test/notify", map[string]any{"seq": i})
	}
	peer.notification(t, AgentMethodSessionCancel, map[string]any{})

	waitForSpoolActive(t, peer.conn)
	peer.conn.notifyMu.Lock()
	memoryRecords := len(peer.conn.queue.memory)
	memoryBytes := peer.conn.queue.memoryBytes
	peer.conn.notifyMu.Unlock()
	if memoryRecords > defaultMaxQueuedNotifications || memoryBytes > defaultMaxQueuedNotificationBytes {
		t.Fatalf("memory tier exceeded its budget: records=%d bytes=%d", memoryRecords, memoryBytes)
	}
	spoolPath, pendingBytes, pendingRecords := spoolSnapshot(peer.conn)
	if spoolPath == "" || pendingBytes <= 0 || pendingRecords <= 0 {
		t.Fatalf("spool snapshot = path %q, bytes %d, records %d", spoolPath, pendingBytes, pendingRecords)
	}
	if _, err := os.Stat(spoolPath); err != nil {
		t.Fatalf("spool file missing while backlog exists: %v", err)
	}
	select {
	case <-peer.conn.Done():
		t.Fatalf("connection closed during a %d notification burst", totalCount)
	default:
	}

	releaseOnce.Do(func() { close(releaseFirst) })

	waitForBackpressureCondition(t, 10*time.Second, "burst to drain", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(methods) == totalCount
	})

	mu.Lock()
	gotSeqs := append([]int(nil), seqs...)
	gotMethods := append([]string(nil), methods...)
	mu.Unlock()

	if len(gotSeqs) != normalCount {
		t.Fatalf("notification count = %d, want %d", len(gotSeqs), normalCount)
	}
	for i, seq := range gotSeqs {
		if seq != i {
			t.Fatalf("notification order broken at %d: got %v", i, gotSeqs)
		}
	}
	if gotMethods[len(gotMethods)-1] != AgentMethodSessionCancel {
		t.Fatalf("critical session/cancel notification was reordered or dropped: %v", gotMethods)
	}

	waitForBackpressureCondition(t, 2*time.Second, "spool cleanup", func() bool {
		cPath, _, _ := spoolSnapshot(peer.conn)
		if cPath != "" {
			return false
		}
		_, err := os.Stat(spoolPath)
		return errors.Is(err, os.ErrNotExist)
	})

	select {
	case <-peer.conn.Done():
		t.Fatal("connection closed after drain")
	default:
	}
}

func TestConnectionResponsePassesNotificationBacklog(t *testing.T) {
	notifyStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	var startedOnce sync.Once
	peer := newBackpressurePeer(t, func(_ context.Context, method string, _ json.RawMessage) (any, *RequestError) {
		if method == "test/notify" {
			startedOnce.Do(func() { close(notifyStarted) })
			<-release
		}
		return nil, nil
	}, defaultConnectionOptions())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resultCh := make(chan error, 1)
	go func() {
		_, err := SendRequest[map[string]any](peer.conn, ctx, "test/remote", nil)
		resultCh <- err
	}()

	requestMessage := peer.readMessage(t)
	responseID := requestMessage["id"]
	if responseID == nil {
		t.Fatalf("outbound request missing id: %#v", requestMessage)
	}

	peer.notification(t, "test/notify", nil)
	select {
	case <-notifyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the notification handler")
	}

	for i := 0; i < defaultMaxQueuedNotifications+64; i++ {
		peer.notification(t, "test/notify", nil)
	}
	waitForSpoolActive(t, peer.conn)

	peer.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      responseID,
		"result":  map[string]any{"ok": true},
	})

	// handleResponse runs on the receive loop, so the response must be accepted
	// even while the notification consumer is blocked on the backlog.
	waitForPendingRequests(t, peer.conn, 0, 2*time.Second)

	select {
	case err := <-resultCh:
		t.Fatalf("request returned before the pre-response backlog drained: %v", err)
	default:
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case err := <-resultCh:
		if err != nil {
			t.Fatalf("request returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request did not return after the backlog drained")
	}
}

func TestConnectionCancelRequestPassesNotificationBacklog(t *testing.T) {
	notifyStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	requestStarted := make(chan struct{}, 1)
	var startedOnce sync.Once
	peer := newBackpressurePeer(t, func(_ context.Context, method string, _ json.RawMessage) (any, *RequestError) {
		switch method {
		case "test/notify":
			startedOnce.Do(func() { close(notifyStarted) })
			<-release
		case "test/request":
			requestStarted <- struct{}{}
		}
		return nil, nil
	}, defaultConnectionOptions())

	peer.notification(t, "test/notify", nil)
	select {
	case <-notifyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the notification handler")
	}

	for i := 0; i < defaultMaxQueuedNotifications+64; i++ {
		peer.notification(t, "test/notify", nil)
	}
	waitForSpoolActive(t, peer.conn)

	peer.request(t, "req-1", "test/request")
	peer.waitInflight(t, "req-1")

	// $/cancel_request is a control notification: it must be handled by the
	// receive loop, not delayed behind the blocked notification consumer.
	peer.notification(t, "$/cancel_request", map[string]any{"requestId": "req-1"})

	response := peer.readMessage(t)
	if id, _ := response["id"].(string); id != "req-1" {
		t.Fatalf("cancel response id = %#v, want req-1", response["id"])
	}
	errorResponse, ok := response["error"].(map[string]any)
	if !ok {
		t.Fatalf("cancel response missing error: %#v", response)
	}
	if code, _ := errorResponse["code"].(float64); code != -32800 {
		t.Fatalf("cancel response code = %#v, want -32800", errorResponse["code"])
	}

	select {
	case <-requestStarted:
		t.Fatal("cancelled request handler started")
	default:
	}

	select {
	case <-peer.conn.Done():
		t.Fatal("connection closed while handling a control cancel")
	default:
	}
}
