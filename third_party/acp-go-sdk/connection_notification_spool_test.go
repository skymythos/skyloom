package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionDrainsSpooledNotificationsOnDisconnect(t *testing.T) {
	const burst = defaultMaxQueuedNotifications + 256

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	var handled atomic.Int64
	peer := newBackpressurePeer(t, func(_ context.Context, method string, _ json.RawMessage) (any, *RequestError) {
		if method != "test/notify" {
			return nil, nil
		}
		if handled.Add(1) == 1 {
			close(firstStarted)
			<-release
		}
		return nil, nil
	}, defaultConnectionOptions())

	peer.notification(t, "test/notify", nil)
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first notification handler")
	}

	for i := 1; i < burst; i++ {
		peer.notification(t, "test/notify", nil)
	}
	waitForBackpressureCondition(t, 2*time.Second, "burst to be enqueued", func() bool {
		return enqueuedNotifications(peer.conn) == burst
	})

	waitForSpoolActive(t, peer.conn)
	spoolPath, _, _ := spoolSnapshot(peer.conn)

	// Peer disconnect must let already accepted notifications drain instead of
	// dropping the in-memory tier or the disk spool.
	if err := peer.input.Close(); err != nil {
		t.Fatalf("close peer input: %v", err)
	}

	select {
	case <-peer.conn.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("connection Done() did not close after peer disconnect")
	}

	releaseOnce.Do(func() { close(release) })

	waitForBackpressureCondition(t, 5*time.Second, "all spooled notifications to drain", func() bool {
		return handled.Load() == burst
	})
	waitForBackpressureCondition(t, 2*time.Second, "inbound context to be canceled after drain", func() bool {
		select {
		case <-peer.conn.inboundCtx.Done():
			return true
		default:
			return false
		}
	})
	waitForBackpressureCondition(t, 2*time.Second, "drained spool file to be removed", func() bool {
		_, err := os.Stat(spoolPath)
		return errors.Is(err, os.ErrNotExist)
	})
}

func TestConnectionNotificationSpoolCapacityLimit(t *testing.T) {
	spoolDir := t.TempDir()
	opts := defaultConnectionOptions()
	opts.maxQueuedNotifications = 4
	opts.maxQueuedNotificationBytes = 1 << 20
	opts.maxNotificationSpoolBytes = 256
	opts.notificationSpoolDir = spoolDir

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	var handled atomic.Int64
	peer := newBackpressurePeer(t, func(_ context.Context, _ string, _ json.RawMessage) (any, *RequestError) {
		if handled.Add(1) == 1 {
			close(firstStarted)
			<-release
		}
		return nil, nil
	}, opts)

	peer.notification(t, "test/notify", nil)
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first notification handler")
	}

	for i := 0; i < 32; i++ {
		if isDone(peer.conn) {
			break
		}
		if err := peer.trySendWithTimeout(map[string]any{"jsonrpc": "2.0", "method": "test/notify"}, 250*time.Millisecond); err != nil {
			break
		}
	}

	select {
	case <-peer.conn.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("connection did not fail closed when the spool budget was exhausted")
	}

	cause := context.Cause(peer.conn.ctx)
	if !errors.Is(cause, errNotificationQueueOverflow) {
		t.Fatalf("expected spool capacity error, got %v", cause)
	}

	entries, err := os.ReadDir(spoolDir)
	if err != nil {
		t.Fatalf("read spool dir: %v", err)
	}
	if len(entries) > 1 {
		t.Fatalf("unexpected spool files: %v", entries)
	}
	if len(entries) == 1 {
		info, err := entries[0].Info()
		if err != nil {
			t.Fatalf("stat spool file: %v", err)
		}
		if info.Size() > opts.maxNotificationSpoolBytes {
			t.Fatalf("spool file size = %d, budget = %d", info.Size(), opts.maxNotificationSpoolBytes)
		}
	}

	releaseOnce.Do(func() { close(release) })
	waitForNotificationBarrierDrain(t, peer.conn, 5*time.Second)
	waitForBackpressureCondition(t, 2*time.Second, "capacity error spool cleanup", func() bool {
		remaining, err := os.ReadDir(spoolDir)
		return err == nil && len(remaining) == 0
	})
}

func isDone(c *Connection) bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

func TestNotificationSpoolCompactionReclaimsConsumedSpace(t *testing.T) {
	opts := defaultConnectionOptions()
	opts.maxNotificationSpoolBytes = 700

	c := &Connection{opts: opts}
	c.notifyCond = sync.NewCond(&c.notifyMu)
	c.queueCond = sync.NewCond(&c.notifyMu)
	t.Cleanup(c.cleanupNotificationSpool)

	enqueue := func(seq uint64) {
		t.Helper()
		msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify", Params: json.RawMessage(`{"pad":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}`)}
		if err := c.spoolNotificationLocked(queuedNotification{seq: seq, msg: msg, size: notificationMessageSize(msg)}); err != nil {
			t.Fatalf("spool notification %d: %v", seq, err)
		}
		if c.queue.spool.writeOffset > opts.maxNotificationSpoolBytes {
			t.Fatalf("physical spool size = %d, budget = %d", c.queue.spool.writeOffset, opts.maxNotificationSpoolBytes)
		}
	}

	readNext := func() queuedNotification {
		t.Helper()
		queued, err := c.readSpoolNotificationLocked()
		if err != nil {
			t.Fatalf("read spooled notification: %v", err)
		}
		c.completedNotificationSeq = queued.seq
		return queued
	}

	for seq := uint64(1); seq <= 3; seq++ {
		enqueue(seq)
	}
	readNext()
	readNext()

	// Without compaction the consumed prefix would make the file exceed the
	// budget even though the live records still fit.
	var seqs []uint64
	for seq := uint64(4); seq <= 8; seq++ {
		enqueue(seq)
	}
	for c.queue.spool != nil {
		queued := readNext()
		seqs = append(seqs, queued.seq)
	}

	want := []uint64{3, 4, 5, 6, 7, 8}
	if len(seqs) != len(want) {
		t.Fatalf("remaining records = %v, want %v", seqs, want)
	}
	for i, seq := range seqs {
		if seq != want[i] {
			t.Fatalf("record order after compaction = %v, want %v", seqs, want)
		}
	}
}
