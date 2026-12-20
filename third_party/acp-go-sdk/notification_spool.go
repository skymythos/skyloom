package acp

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	// maxNotificationSpoolRecordBytes mirrors the receive scanner's line limit.
	maxNotificationSpoolRecordBytes = 10 << 20

	// notificationSpoolCompactChunk bounds the temporary buffer used when
	// reclaiming consumed spool space.
	notificationSpoolCompactChunk = 64 << 10

	// notificationSpoolCompactThreshold lets the consumer reclaim space in the
	// background instead of making the receive loop compact at the hard budget.
	notificationSpoolCompactThreshold = 1 << 20

	notificationSpoolHeaderSize = 12
)

type notificationSpoolState struct {
	file        *os.File
	path        string
	writeOffset int64
	readOffset  int64

	// pendingBytes is the live (unread) disk budget currently in use. Physical
	// space is reclaimed by compaction so a long-lived connection does not
	// accumulate a permanently growing spool file.
	pendingBytes   int64
	pendingRecords int
}

func createNotificationSpoolFile(dir string) (*os.File, string, error) {
	file, err := os.CreateTemp(dir, "acp-notifications-*.spool")
	if err != nil {
		return nil, "", err
	}
	return file, file.Name(), nil
}

// spoolNotificationLocked appends one length-prefixed record to the tail of the
// spool. It is called with notifyMu held. A failed write rolls the file back to
// the previous offset and rejects only the failed record; previously accepted
// records remain available for the shutdown drain.
func (c *Connection) spoolNotificationLocked(queued queuedNotification) error {
	spool, err := c.ensureNotificationSpoolLocked()
	if err != nil {
		return err
	}

	payload, err := json.Marshal(queued.msg)
	if err != nil {
		return fmt.Errorf("%w: marshal: %v", errNotificationSpoolIO, err)
	}
	if len(payload) > maxNotificationSpoolRecordBytes {
		return fmt.Errorf("%w: record size %d exceeds limit %d", errNotificationQueueOverflow, len(payload), maxNotificationSpoolRecordBytes)
	}

	frameSize := int64(notificationSpoolHeaderSize + len(payload))
	if err := c.makeSpoolRoomLocked(spool, frameSize); err != nil {
		return err
	}

	frame := make([]byte, notificationSpoolHeaderSize, notificationSpoolHeaderSize+len(payload))
	binary.BigEndian.PutUint64(frame[0:8], queued.seq)
	binary.BigEndian.PutUint32(frame[8:12], uint32(len(payload)))
	frame = append(frame, payload...)
	if err := writeNotificationSpoolRecord(spool, frame); err != nil {
		return err
	}

	spool.writeOffset += frameSize
	spool.pendingBytes += frameSize
	spool.pendingRecords++
	c.queue.spoolActive = true
	return nil
}

func (c *Connection) ensureNotificationSpoolLocked() (*notificationSpoolState, error) {
	if c.queue.spool != nil {
		return c.queue.spool, nil
	}
	file, path, err := c.opts.createNotificationSpool(c.opts.notificationSpoolDir)
	if err != nil {
		return nil, fmt.Errorf("%w: create: %v", errNotificationSpoolIO, err)
	}
	c.queue.spool = &notificationSpoolState{file: file, path: path}
	return c.queue.spool, nil
}

func (c *Connection) makeSpoolRoomLocked(spool *notificationSpoolState, frameSize int64) error {
	if spool.writeOffset+frameSize > c.opts.maxNotificationSpoolBytes {
		// Consumed records still occupy file space until compacted. Reclaim the
		// prefix before deciding that the physical budget is exhausted.
		if err := c.compactSpoolLocked(); err != nil {
			wrapped := fmt.Errorf("%w: compact: %v", errNotificationSpoolIO, err)
			// In-place compaction may have overwritten part of the unread source
			// before failing, so the spool can no longer be trusted.
			c.abortNotificationQueueLocked(wrapped)
			return wrapped
		}
	}
	if spool.pendingBytes+frameSize > c.opts.maxNotificationSpoolBytes {
		return fmt.Errorf("%w: spool limit %d bytes reached (pending %d, next %d)", errNotificationQueueOverflow, c.opts.maxNotificationSpoolBytes, spool.pendingBytes, frameSize)
	}
	return nil
}

func writeNotificationSpoolRecord(spool *notificationSpoolState, frame []byte) error {
	previousOffset := spool.writeOffset
	written, writeErr := spool.file.WriteAt(frame, previousOffset)
	if writeErr == nil && written == len(frame) {
		return nil
	}
	if writeErr == nil {
		writeErr = io.ErrShortWrite
	}
	if truncateErr := spool.file.Truncate(previousOffset); truncateErr != nil {
		// The caller will close the spool; a failed truncate only leaves bytes
		// beyond the accepted record count, which are never read.
		return fmt.Errorf("%w: write: %v (truncate: %v)", errNotificationSpoolIO, writeErr, truncateErr)
	}
	// Keep records that were already accepted so the shutdown drain can
	// process them. Only the failed record is rejected.
	return fmt.Errorf("%w: write: %v", errNotificationSpoolIO, writeErr)
}

// maybeCompactSpoolLocked reclaims consumed space from the notification
// consumer. A compaction failure is fatal because the in-place copy may have
// partially overwritten unread records.
func (c *Connection) maybeCompactSpoolLocked() error {
	spool := c.queue.spool
	if spool == nil {
		return nil
	}
	if spool.readOffset < notificationSpoolCompactThreshold || spool.readOffset < spool.pendingBytes {
		return nil
	}
	return c.compactSpoolLocked()
}

// compactSpoolLocked moves unread records to the front of the file and
// truncates the consumed prefix. Chunks are copied forward from a lower
// destination offset, so unread source bytes are not overwritten before they
// are copied.
func (c *Connection) compactSpoolLocked() error {
	spool := c.queue.spool
	if spool == nil {
		return nil
	}

	remaining := spool.writeOffset - spool.readOffset
	if remaining <= 0 {
		spool.readOffset = 0
		spool.writeOffset = 0
		spool.pendingBytes = 0
		return nil
	}
	if spool.readOffset == 0 {
		return nil
	}

	if err := copyNotificationSpoolChunks(spool, remaining); err != nil {
		return err
	}
	if err := spool.file.Truncate(remaining); err != nil {
		return fmt.Errorf("truncate compacted spool: %v", err)
	}
	spool.readOffset = 0
	spool.writeOffset = remaining
	return nil
}

func copyNotificationSpoolChunks(spool *notificationSpoolState, remaining int64) error {
	buffer := make([]byte, notificationSpoolCompactChunk)
	var copied int64
	for copied < remaining {
		chunk := int64(len(buffer))
		if remaining-copied < chunk {
			chunk = remaining - copied
		}
		if err := copyNotificationSpoolChunk(spool, buffer[:chunk], copied); err != nil {
			return err
		}
		copied += chunk
	}
	return nil
}

func copyNotificationSpoolChunk(spool *notificationSpoolState, buffer []byte, destination int64) error {
	source := spool.readOffset + destination
	if n, err := spool.file.ReadAt(buffer, source); err != nil || int64(n) != int64(len(buffer)) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read compaction chunk: %v", err)
	}
	if n, err := spool.file.WriteAt(buffer, destination); err != nil || int64(n) != int64(len(buffer)) {
		if err == nil {
			err = io.ErrShortWrite
		}
		return fmt.Errorf("write compaction chunk: %v", err)
	}
	return nil
}

func (c *Connection) readSpoolNotificationLocked() (queuedNotification, error) {
	spool := c.queue.spool
	if spool == nil {
		c.clearSpoolLocked("missing file")
		return queuedNotification{}, fmt.Errorf("%w: spool state missing", errNotificationSpoolIO)
	}

	seq, payloadLen, err := c.readSpoolHeaderLocked(spool)
	if err != nil {
		c.clearSpoolLocked("read header failed")
		return queuedNotification{}, err
	}

	msg, err := readSpoolPayload(spool, spool.readOffset+notificationSpoolHeaderSize, payloadLen)
	if err != nil {
		c.clearSpoolLocked("read payload failed")
		return queuedNotification{}, err
	}

	frameSize := int64(notificationSpoolHeaderSize) + int64(payloadLen)
	if err := c.consumeSpoolRecordLocked(spool, frameSize); err != nil {
		return queuedNotification{}, err
	}
	return queuedNotification{seq: seq, msg: msg, size: notificationMessageSize(msg)}, nil
}

func (c *Connection) readSpoolHeaderLocked(spool *notificationSpoolState) (uint64, uint32, error) {
	var header [notificationSpoolHeaderSize]byte
	if n, err := spool.file.ReadAt(header[:], spool.readOffset); err != nil || n != len(header) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return 0, 0, fmt.Errorf("%w: read header: %v", errNotificationSpoolIO, err)
	}

	seq := binary.BigEndian.Uint64(header[0:8])
	payloadLen := binary.BigEndian.Uint32(header[8:12])
	if payloadLen > maxNotificationSpoolRecordBytes {
		return 0, 0, fmt.Errorf("%w: record size %d exceeds limit", errNotificationSpoolIO, payloadLen)
	}
	frameSize := int64(notificationSpoolHeaderSize) + int64(payloadLen)
	if frameSize > spool.pendingBytes {
		return 0, 0, fmt.Errorf("%w: frame size %d exceeds pending bytes %d", errNotificationSpoolIO, frameSize, spool.pendingBytes)
	}
	// The handler completion contract requires notifications to be delivered in
	// sequence. A corrupted or tampered header must fail before the record is
	// handed to a handler, otherwise completeNotification would observe an
	// unexpected sequence after the handler returns.
	expectedSeq := c.completedNotificationSeq + 1
	if seq != expectedSeq {
		return 0, 0, fmt.Errorf("%w: unexpected notification sequence %d, want %d", errNotificationSpoolIO, seq, expectedSeq)
	}
	return seq, payloadLen, nil
}

func readSpoolPayload(spool *notificationSpoolState, offset int64, payloadLen uint32) (*anyMessage, error) {
	payload := make([]byte, int(payloadLen))
	if n, err := spool.file.ReadAt(payload, offset); err != nil || n != len(payload) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("%w: read payload: %v", errNotificationSpoolIO, err)
	}

	var msg anyMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return nil, fmt.Errorf("%w: decode: %v", errNotificationSpoolIO, err)
	}
	return &msg, nil
}

func (c *Connection) consumeSpoolRecordLocked(spool *notificationSpoolState, frameSize int64) error {
	spool.readOffset += frameSize
	spool.pendingBytes -= frameSize
	spool.pendingRecords--
	if spool.pendingRecords == 0 {
		c.clearSpoolLocked("drained")
		return nil
	}
	if err := c.maybeCompactSpoolLocked(); err != nil {
		wrapped := fmt.Errorf("%w: compact: %v", errNotificationSpoolIO, err)
		c.abortNotificationQueueLocked(wrapped)
		return wrapped
	}
	return nil
}

func (c *Connection) cleanupNotificationSpool() {
	c.notifyMu.Lock()
	c.clearSpoolLocked("connection closed")
	c.notifyMu.Unlock()
}

// clearSpoolLocked closes and removes the spool file. Cleanup failures are
// diagnostic only: the connection is already done with the file, and the
// remaining queue state has been cleared so no later read can observe it.
func (c *Connection) clearSpoolLocked(reason string) {
	spool := c.queue.spool
	c.queue.spool = nil
	c.queue.spoolActive = false
	if spool == nil {
		return
	}

	if err := spool.file.Close(); err != nil {
		c.loggerOrDefault().Warn("failed to close notification spool", "err", err, "path", spool.path, "reason", reason)
	}
	if err := os.Remove(spool.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		c.loggerOrDefault().Warn("failed to remove notification spool", "err", err, "path", spool.path, "reason", reason)
	}
}
