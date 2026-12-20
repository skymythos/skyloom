package terminalbroker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newTestWSConn(t *testing.T) *websocket.Conn {
	t.Helper()
	serverConnCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Subprotocol}})
		if err != nil {
			return
		}
		serverConnCh <- conn
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	clientConn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{Subprotocol}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	t.Cleanup(func() { _ = clientConn.CloseNow() })
	srvConn := <-serverConnCh
	t.Cleanup(func() { _ = srvConn.CloseNow() })
	return srvConn
}

func assertSessionReplayInvariants(t *testing.T, s *session, maxReplay int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.frames) > 1 && s.replayBytes > maxReplay {
		t.Fatalf("replayBytes=%d exceeds maxReplayBytes=%d with %d frames", s.replayBytes, maxReplay, len(s.frames))
	}
	var sum int
	var prevSeq uint64
	for _, f := range s.frames {
		if f.Seq <= prevSeq {
			t.Fatalf("non-monotonic replay seq: %d <= %d", f.Seq, prevSeq)
		}
		prevSeq = f.Seq
		raw, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			t.Fatalf("invalid base64 frame data: %v", err)
		}
		sum += len(raw)
	}
	if sum != s.replayBytes {
		t.Fatalf("replayBytes=%d != decoded sum=%d", s.replayBytes, sum)
	}
}

func TestSessionRingBufferAndAckSimulation(t *testing.T) {
	t.Parallel()
	const maxReplay = 256
	for _, seed := range []uint64{1, 42, 20261208} {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
			broker := &Broker{maxReplayBytes: maxReplay, reconnectGrace: time.Minute, keepDetachedAlive: true}
			sess := &session{broker: broker, nextSeq: 1, done: make(chan struct{})}

			var lastPublished uint64
			for step := range 120 {
				switch rng.IntN(3) {
				case 0, 1:
					size := rng.IntN(160) + 1
					payload := []byte(strings.Repeat("x", size))
					sess.publishOutput(payload)
					lastPublished++
				case 2:
					if lastPublished == 0 {
						break
					}
					ackSeq := uint64(rng.IntN(int(lastPublished)) + 1)
					if err := sess.apply(Frame{Type: FrameAck, Seq: ackSeq}); err != nil {
						t.Fatalf("step %d apply ack(%d): %v", step, ackSeq, err)
					}
				}
				assertSessionReplayInvariants(t, sess, maxReplay)
			}

			client := &terminalClient{connection: newTestWSConn(t), frames: make(chan Frame, 64), done: make(chan struct{})}
			lastSeq := uint64(rng.IntN(int(lastPublished + 1)))
			replay, previous := sess.attachClient(client, lastSeq)
			if previous != nil {
				t.Fatalf("expected nil previous client, got %+v", previous)
			}
			for _, f := range replay {
				if f.Seq <= lastSeq {
					t.Fatalf("replayed frame seq %d <= requested lastSeq %d", f.Seq, lastSeq)
				}
			}
			sess.detach(client)
			client.stop(websocket.StatusNormalClosure, "done")
		})
	}
}

func TestSessionLeaseTakeoverAndSlowClientSimulation(t *testing.T) {
	t.Parallel()
	broker, err := New(Config{
		Context:           context.Background(),
		KeepDetachedAlive: true,
		Resolve:           func(context.Context, *http.Request) (Target, error) { return Target{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	sess := &session{
		broker:  broker,
		target:  Target{ID: "term-dst", UserID: "u1"},
		nextSeq: 1,
		done:    make(chan struct{}),
	}
	broker.mu.Lock()
	broker.sessions["term-dst"] = sess
	broker.mu.Unlock()
	t.Cleanup(func() { _ = broker.Close() })

	clientA := &terminalClient{connection: newTestWSConn(t), frames: make(chan Frame, 64), done: make(chan struct{})}
	sess.attachClient(clientA, 0)
	if !broker.Active() {
		t.Fatal("expected broker.Active() == true while clientA attached")
	}
	sess.publishOutput([]byte("alpha"))
	sess.publishOutput([]byte("beta"))

	clientB := &terminalClient{connection: newTestWSConn(t), frames: make(chan Frame, 64), done: make(chan struct{})}
	replay, prev := sess.attachClient(clientB, 1)
	if prev != clientA {
		t.Fatalf("expected previous=clientA, got %+v", prev)
	}
	prev.stop(websocket.StatusPolicyViolation, "replaced")
	<-clientA.done
	if len(replay) != 1 || replay[0].Seq != 2 {
		t.Fatalf("unexpected replay after lastSeq=1: %+v", replay)
	}

	for range 80 {
		sess.publishOutput([]byte("flood"))
	}
	select {
	case <-clientB.done:
	default:
		t.Fatal("expected slow clientB to be closed on backpressure without blocking publishOutput")
	}
	sess.detach(clientB)
	if broker.Active() {
		t.Fatal("expected broker.Active() == false after detach")
	}
}

func TestSessionConcurrentPublisherAndAckRace(t *testing.T) {
	t.Parallel()
	broker := &Broker{maxReplayBytes: 512, reconnectGrace: time.Minute, keepDetachedAlive: true}
	sess := &session{broker: broker, nextSeq: 1, done: make(chan struct{})}
	client := &terminalClient{connection: newTestWSConn(t), frames: make(chan Frame, 64), done: make(chan struct{})}
	sess.attachClient(client, 0)

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		<-start
		for range 100 {
			sess.publishOutput([]byte("concurrent-chunk"))
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		for i := range uint64(50) {
			_ = sess.apply(Frame{Type: FrameAck, Seq: i * 2})
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		for range 100 {
			select {
			case <-client.frames:
			case <-client.done:
				return
			}
		}
	}()
	close(start)
	wg.Wait()
	sess.detach(client)
	client.stop(websocket.StatusNormalClosure, "finished")
	assertSessionReplayInvariants(t, sess, broker.maxReplayBytes)
}

func FuzzTerminalFrameDecodeAndApply(f *testing.F) {
	f.Add([]byte(`{"type":"ack","seq":3}`))
	f.Add([]byte(`{"type":"resize","cols":120,"rows":40}`))
	f.Add([]byte(`{"type":"input","data":"aGVsbG8="}`))
	f.Fuzz(func(_ *testing.T, raw []byte) {
		var frame Frame
		if json.Unmarshal(raw, &frame) != nil {
			return
		}
		sess := &session{broker: &Broker{maxReplayBytes: 256, reconnectGrace: time.Minute}, nextSeq: 1, done: make(chan struct{})}
		_ = sess.apply(frame)
	})
}
