package acp

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionNotificationSpoolFailures(t *testing.T) {
	runFault := func(t *testing.T, opts connectionOptions) {
		t.Helper()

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

		// The consumer removes the first notification from memory before the
		// handler blocks, so these two fill the one-slot memory tier and force
		// the next notification into the spool.
		for i := 0; i < 2; i++ {
			if err := peer.trySendWithTimeout(map[string]any{"jsonrpc": "2.0", "method": "test/notify"}, time.Second); err != nil {
				t.Fatalf("send fault trigger %d: %v", i, err)
			}
		}

		select {
		case <-peer.conn.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("connection did not fail closed on spool fault")
		}

		cause := context.Cause(peer.conn.ctx)
		if !errors.Is(cause, errNotificationSpoolIO) {
			t.Fatalf("expected spool I/O error, got %v", cause)
		}

		releaseOnce.Do(func() { close(release) })
		waitForNotificationBarrierDrain(t, peer.conn, 2*time.Second)
	}

	t.Run("create", func(t *testing.T) {
		opts := defaultConnectionOptions()
		opts.maxQueuedNotifications = 1
		opts.createNotificationSpool = func(string) (*os.File, string, error) {
			return nil, "", errors.New("injected spool create failure")
		}
		runFault(t, opts)
	})

	t.Run("write", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "read-only.spool")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatalf("create read-only spool file: %v", err)
		}

		opts := defaultConnectionOptions()
		opts.maxQueuedNotifications = 1
		opts.createNotificationSpool = func(string) (*os.File, string, error) {
			file, err := os.Open(path)
			return file, path, err
		}
		runFault(t, opts)

		waitForBackpressureCondition(t, 2*time.Second, "failed spool file cleanup", func() bool {
			_, err := os.Stat(path)
			return errors.Is(err, os.ErrNotExist)
		})
	})

	t.Run("compact", func(t *testing.T) {
		opts := defaultConnectionOptions()
		c := &Connection{opts: opts}
		c.notifyCond = sync.NewCond(&c.notifyMu)
		c.queueCond = sync.NewCond(&c.notifyMu)
		c.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
		t.Cleanup(c.cleanupNotificationSpool)

		enqueue := func(seq uint64) {
			msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify", Params: json.RawMessage(`{"pad":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}`)}
			if err := c.spoolNotificationLocked(queuedNotification{seq: seq, msg: msg, size: notificationMessageSize(msg)}); err != nil {
				t.Fatalf("spool notification %d: %v", seq, err)
			}
		}
		for seq := uint64(1); seq <= 3; seq++ {
			enqueue(seq)
		}
		first, err := c.readSpoolNotificationLocked()
		if err != nil {
			t.Fatalf("read first record: %v", err)
		}
		c.completedNotificationSeq = first.seq
		second, err := c.readSpoolNotificationLocked()
		if err != nil {
			t.Fatalf("read second record: %v", err)
		}
		c.completedNotificationSeq = second.seq

		path := c.queue.spool.path
		if err := c.queue.spool.file.Close(); err != nil {
			t.Fatalf("close writable spool: %v", err)
		}
		readOnly, err := os.Open(path)
		if err != nil {
			t.Fatalf("open read-only spool: %v", err)
		}
		c.queue.spool.file = readOnly

		// Shrink the physical budget so the next append must compact first.
		c.opts.maxNotificationSpoolBytes = c.queue.spool.writeOffset
		msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify"}
		err = c.spoolNotificationLocked(queuedNotification{seq: 4, msg: msg, size: notificationMessageSize(msg)})
		if !errors.Is(err, errNotificationSpoolIO) {
			t.Fatalf("compaction fault = %v, want spool I/O error", err)
		}
		if c.queue.failedErr == nil {
			t.Fatal("compaction fault did not mark the queue as failed")
		}
		if c.queue.spool != nil {
			t.Fatal("compaction fault left the spool active")
		}
	})
}

func TestNotificationSpoolRejectsUnexpectedSequence(t *testing.T) {
	opts := defaultConnectionOptions()
	c := &Connection{opts: opts}
	c.notifyCond = sync.NewCond(&c.notifyMu)
	c.queueCond = sync.NewCond(&c.notifyMu)
	t.Cleanup(c.cleanupNotificationSpool)

	msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify"}
	if err := c.spoolNotificationLocked(queuedNotification{seq: 1, msg: msg, size: notificationMessageSize(msg)}); err != nil {
		t.Fatalf("spool notification: %v", err)
	}

	var seqHeader [8]byte
	binary.BigEndian.PutUint64(seqHeader[:], 2)
	if _, err := c.queue.spool.file.WriteAt(seqHeader[:], 0); err != nil {
		t.Fatalf("corrupt spool sequence header: %v", err)
	}

	if _, err := c.readSpoolNotificationLocked(); !errors.Is(err, errNotificationSpoolIO) {
		t.Fatalf("corrupted sequence read = %v, want spool I/O error", err)
	}
	if c.queue.spool != nil {
		t.Fatal("corrupted sequence left the spool active")
	}
	if c.completedNotificationSeq != 0 {
		t.Fatalf("corrupted sequence advanced completion to %d", c.completedNotificationSeq)
	}
}

func TestConnectionCompactionFailureDuringInflightCompletion(t *testing.T) {
	opts := defaultConnectionOptions()
	opts.maxQueuedNotifications = 1
	opts.maxQueuedNotificationBytes = 1 << 20
	opts.maxNotificationSpoolBytes = 1 << 20
	opts.notificationSpoolDir = t.TempDir()

	releaseFirst := make(chan struct{})
	releaseInflight := make(chan struct{})
	firstStarted := make(chan struct{})
	inflightStarted := make(chan struct{})
	inflightDone := make(chan struct{})
	var releaseFirstOnce, releaseInflightOnce sync.Once
	t.Cleanup(func() {
		releaseFirstOnce.Do(func() { close(releaseFirst) })
		releaseInflightOnce.Do(func() { close(releaseInflight) })
	})

	var handled atomic.Int64
	peer := newBackpressurePeer(t, func(_ context.Context, method string, _ json.RawMessage) (any, *RequestError) {
		if method != "test/notify" {
			return nil, nil
		}
		switch handled.Add(1) {
		case 1:
			close(firstStarted)
			<-releaseFirst
		case 3:
			close(inflightStarted)
			<-releaseInflight
			close(inflightDone)
		}
		return nil, nil
	}, opts)

	peer.notification(t, "test/notify", nil)
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first notification handler")
	}

	// B fills the single memory slot; C, D and E spill to disk. After A is
	// released, the consumer handles B and then blocks in C with D and E still
	// pending, so the spool has a consumed prefix.
	for i := 0; i < 4; i++ {
		peer.notification(t, "test/notify", nil)
	}
	waitForBackpressureCondition(t, 2*time.Second, "all notifications to be enqueued", func() bool {
		return enqueuedNotifications(peer.conn) == 5
	})
	waitForSpoolActive(t, peer.conn)

	releaseFirstOnce.Do(func() { close(releaseFirst) })
	select {
	case <-inflightStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the spooled notification handler")
	}

	peer.conn.notifyMu.Lock()
	spool := peer.conn.queue.spool
	if spool == nil {
		peer.conn.notifyMu.Unlock()
		t.Fatal("spool disappeared while a spooled handler was in flight")
	}
	spoolPath := spool.path
	readOffset := spool.readOffset
	pendingRecords := spool.pendingRecords
	writeOffset := spool.writeOffset
	setupErr := spool.file.Close()
	if setupErr == nil {
		readOnly, openErr := os.Open(spoolPath)
		if openErr == nil {
			spool.file = readOnly
		}
		setupErr = openErr
	}
	// Force the next append to compact the consumed prefix first.
	peer.conn.opts.maxNotificationSpoolBytes = writeOffset
	peer.conn.notifyMu.Unlock()

	if setupErr != nil {
		t.Fatalf("make spool read-only: %v", setupErr)
	}
	if readOffset == 0 || pendingRecords < 2 {
		t.Fatalf("spool state = read offset %d, pending %d; want a consumed prefix and unread records", readOffset, pendingRecords)
	}

	// The receive loop appends this notification and fails compaction. It
	// aborts the queue while the C handler is still blocked, which previously
	// made the later C completion panic.
	if err := peer.trySendWithTimeout(map[string]any{"jsonrpc": "2.0", "method": "test/notify"}, 2*time.Second); err != nil {
		t.Fatalf("send compaction trigger: %v", err)
	}

	select {
	case <-peer.conn.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("connection did not fail closed after compaction failure")
	}
	if cause := context.Cause(peer.conn.ctx); !errors.Is(cause, errNotificationSpoolIO) {
		t.Fatalf("connection cause = %v, want spool I/O error", cause)
	}

	releaseInflightOnce.Do(func() { close(releaseInflight) })
	select {
	case <-inflightDone:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight handler did not finish after release")
	}

	waitForBackpressureCondition(t, 2*time.Second, "queue to report the compaction failure", func() bool {
		peer.conn.notifyMu.Lock()
		defer peer.conn.notifyMu.Unlock()
		return peer.conn.queue.failedErr != nil
	})

	peer.conn.notifyMu.Lock()
	completed := peer.conn.completedNotificationSeq
	enqueued := peer.conn.lastEnqueuedNotificationSeq
	peer.conn.notifyMu.Unlock()
	if completed != 2 {
		t.Fatalf("completed sequence after abort = %d, want 2 (in-flight completion must be ignored)", completed)
	}
	if enqueued != 5 {
		t.Fatalf("enqueued sequence after failed append = %d, want 5", enqueued)
	}
}
