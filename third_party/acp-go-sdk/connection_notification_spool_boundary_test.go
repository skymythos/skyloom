package acp

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newSpoolUnitConnection(t *testing.T) *Connection {
	t.Helper()

	c := &Connection{opts: defaultConnectionOptions()}
	c.notifyCond = sync.NewCond(&c.notifyMu)
	c.queueCond = sync.NewCond(&c.notifyMu)
	c.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(c.cleanupNotificationSpool)
	return c
}

func spoolSingleNotification(t *testing.T, c *Connection) *notificationSpoolState {
	t.Helper()

	msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify"}
	if err := c.spoolNotificationLocked(queuedNotification{seq: 1, msg: msg, size: notificationMessageSize(msg)}); err != nil {
		t.Fatalf("spool notification: %v", err)
	}
	if c.queue.spool == nil {
		t.Fatal("spool was not created")
	}
	return c.queue.spool
}

func TestNotificationSpoolCreateFailure(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "missing", "spool")
	if _, _, err := createNotificationSpoolFile(missingDir); err == nil {
		t.Fatal("expected spool creation to fail for a missing directory")
	}
}

func TestNotificationSpoolEncodingLimits(t *testing.T) {
	t.Run("marshal", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify", Params: json.RawMessage("{")}
		err := c.spoolNotificationLocked(queuedNotification{seq: 1, msg: msg, size: notificationMessageSize(msg)})
		if !errors.Is(err, errNotificationSpoolIO) {
			t.Fatalf("marshal failure = %v, want spool I/O error", err)
		}
	})

	t.Run("record size", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		params := json.RawMessage(`"` + strings.Repeat("x", maxNotificationSpoolRecordBytes+1) + `"`)
		msg := &anyMessage{JSONRPC: "2.0", Method: "test/notify", Params: params}
		err := c.spoolNotificationLocked(queuedNotification{seq: 1, msg: msg, size: notificationMessageSize(msg)})
		if !errors.Is(err, errNotificationQueueOverflow) {
			t.Fatalf("oversized record = %v, want queue overflow", err)
		}
	})
}

func TestNotificationSpoolReadFailures(t *testing.T) {
	assertSpoolIOFailure := func(t *testing.T, c *Connection) {
		t.Helper()
		if _, err := c.readSpoolNotificationLocked(); !errors.Is(err, errNotificationSpoolIO) {
			t.Fatalf("corrupted spool read = %v, want spool I/O error", err)
		}
		if c.queue.spool != nil {
			t.Fatal("corrupted spool read left the spool active")
		}
	}

	t.Run("missing state", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		assertSpoolIOFailure(t, c)
	})

	t.Run("truncated header", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		if err := spool.file.Truncate(notificationSpoolHeaderSize - 2); err != nil {
			t.Fatalf("truncate spool header: %v", err)
		}
		assertSpoolIOFailure(t, c)
	})

	t.Run("payload length over limit", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		var payloadLen [4]byte
		binary.BigEndian.PutUint32(payloadLen[:], maxNotificationSpoolRecordBytes+1)
		if _, err := spool.file.WriteAt(payloadLen[:], 8); err != nil {
			t.Fatalf("corrupt payload length: %v", err)
		}
		assertSpoolIOFailure(t, c)
	})

	t.Run("frame exceeds pending", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		var payloadLen [4]byte
		binary.BigEndian.PutUint32(payloadLen[:], uint32(spool.pendingBytes))
		if _, err := spool.file.WriteAt(payloadLen[:], 8); err != nil {
			t.Fatalf("corrupt payload length: %v", err)
		}
		assertSpoolIOFailure(t, c)
	})

	t.Run("truncated payload", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		if err := spool.file.Truncate(notificationSpoolHeaderSize); err != nil {
			t.Fatalf("truncate spool payload: %v", err)
		}
		assertSpoolIOFailure(t, c)
	})

	t.Run("invalid payload json", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		if _, err := spool.file.WriteAt([]byte("x"), notificationSpoolHeaderSize); err != nil {
			t.Fatalf("corrupt payload: %v", err)
		}
		assertSpoolIOFailure(t, c)
	})
}

func TestNotificationSpoolCompactionBoundaries(t *testing.T) {
	t.Run("missing spool", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		if err := c.maybeCompactSpoolLocked(); err != nil {
			t.Fatalf("maybe compact without a spool: %v", err)
		}
		if err := c.compactSpoolLocked(); err != nil {
			t.Fatalf("compact without a spool: %v", err)
		}
	})

	t.Run("no consumed prefix", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		writeOffset := spool.writeOffset
		if err := c.compactSpoolLocked(); err != nil {
			t.Fatalf("compact with no consumed prefix: %v", err)
		}
		if spool.readOffset != 0 || spool.writeOffset != writeOffset {
			t.Fatalf("spool offsets changed: read=%d write=%d", spool.readOffset, spool.writeOffset)
		}
	})

	t.Run("fully consumed", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		spool.readOffset = spool.writeOffset
		if err := c.compactSpoolLocked(); err != nil {
			t.Fatalf("compact fully consumed spool: %v", err)
		}
		if spool.readOffset != 0 || spool.writeOffset != 0 || spool.pendingBytes != 0 {
			t.Fatalf("fully consumed spool = read %d, write %d, pending %d", spool.readOffset, spool.writeOffset, spool.pendingBytes)
		}
	})

	t.Run("read chunk failure", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		frameSize := spool.writeOffset
		spool.readOffset = notificationSpoolCompactThreshold
		spool.writeOffset = spool.readOffset + frameSize
		spool.pendingBytes = frameSize
		spool.pendingRecords = 1
		if err := c.maybeCompactSpoolLocked(); err == nil {
			t.Fatal("expected compact read failure on a truncated spool")
		}
	})

	t.Run("write chunk failure", func(t *testing.T) {
		c := newSpoolUnitConnection(t)
		spool := spoolSingleNotification(t, c)
		path := spool.path
		if err := spool.file.Close(); err != nil {
			t.Fatalf("close writable spool: %v", err)
		}
		readOnly, err := os.Open(path)
		if err != nil {
			t.Fatalf("open read-only spool: %v", err)
		}
		spool.file = readOnly
		spool.readOffset = 1
		if err := c.compactSpoolLocked(); err == nil {
			t.Fatal("expected compact write failure on a read-only spool")
		}
	})
}

func TestNotificationSpoolConsumeCompactionFailure(t *testing.T) {
	c := newSpoolUnitConnection(t)
	spool := spoolSingleNotification(t, c)
	frameSize := spool.writeOffset
	path := spool.path
	if err := spool.file.Truncate(notificationSpoolCompactThreshold + 2*frameSize); err != nil {
		t.Fatalf("extend spool for compaction: %v", err)
	}
	if err := spool.file.Close(); err != nil {
		t.Fatalf("close writable spool: %v", err)
	}
	readOnly, err := os.Open(path)
	if err != nil {
		t.Fatalf("open read-only spool: %v", err)
	}
	spool.file = readOnly
	spool.readOffset = notificationSpoolCompactThreshold
	spool.writeOffset = spool.readOffset + 2*frameSize
	spool.pendingBytes = 2 * frameSize
	spool.pendingRecords = 2

	if err := c.consumeSpoolRecordLocked(spool, frameSize); !errors.Is(err, errNotificationSpoolIO) {
		t.Fatalf("consume compact failure = %v, want spool I/O error", err)
	}
	if c.queue.failedErr == nil {
		t.Fatal("consume compact failure did not mark the queue as failed")
	}
	if c.queue.spool != nil {
		t.Fatal("consume compact failure left the spool active")
	}
}

func TestNotificationSpoolCleanupFailures(t *testing.T) {
	c := newSpoolUnitConnection(t)
	spool := spoolSingleNotification(t, c)
	path := spool.path

	if err := spool.file.Close(); err != nil {
		t.Fatalf("close spool: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove spool file: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("replace spool with directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatalf("populate spool directory: %v", err)
	}

	c.clearSpoolLocked("test cleanup failure")
	if c.queue.spool != nil {
		t.Fatal("failed cleanup left the spool active")
	}
}
