package acp

import (
	"errors"
	"os"
	"time"
)

const (
	notificationQueueDrainTimeout = 5 * time.Second

	// defaultMaxQueuedNotifications bounds the in-memory first tier of the
	// notification queue by record count.
	defaultMaxQueuedNotifications = 1024

	// defaultMaxQueuedNotificationBytes additionally bounds the in-memory tier
	// by payload size. A single oversized notification is spooled instead.
	defaultMaxQueuedNotificationBytes = 8 << 20

	// defaultMaxNotificationSpoolBytes bounds the on-disk overflow tier. Once
	// this budget is exhausted the connection fails closed rather than dropping
	// notifications silently or growing without bound.
	defaultMaxNotificationSpoolBytes = 64 << 20
)

var (
	errNotificationQueueOverflow = errors.New("notification queue overflow")
	errNotificationSpoolIO       = errors.New("notification spool I/O error")
	errNotificationQueueClosed   = errors.New("notification queue closed")
)

// connectionOptions carries the queue budgets. It stays unexported so the
// public constructor keeps its existing shape; tests in this package can tune
// the tiers and inject spool failures.
type connectionOptions struct {
	maxQueuedNotifications     int
	maxQueuedNotificationBytes int64
	maxNotificationSpoolBytes  int64
	notificationSpoolDir       string
	createNotificationSpool    func(dir string) (*os.File, string, error)
}

func defaultConnectionOptions() connectionOptions {
	return connectionOptions{
		maxQueuedNotifications:     defaultMaxQueuedNotifications,
		maxQueuedNotificationBytes: defaultMaxQueuedNotificationBytes,
		maxNotificationSpoolBytes:  defaultMaxNotificationSpoolBytes,
		createNotificationSpool:    createNotificationSpoolFile,
	}
}

func (o connectionOptions) normalized() connectionOptions {
	defaults := defaultConnectionOptions()
	if o.maxQueuedNotifications <= 0 {
		o.maxQueuedNotifications = defaults.maxQueuedNotifications
	}
	if o.maxQueuedNotificationBytes <= 0 {
		o.maxQueuedNotificationBytes = defaults.maxQueuedNotificationBytes
	}
	if o.maxNotificationSpoolBytes <= 0 {
		o.maxNotificationSpoolBytes = defaults.maxNotificationSpoolBytes
	}
	if o.createNotificationSpool == nil {
		o.createNotificationSpool = defaults.createNotificationSpool
	}
	return o
}

type notificationQueueState struct {
	// memory is the first tier. It only grows while spoolActive is false, so a
	// spooled notification can never be overtaken by a later in-memory one.
	memory      []queuedNotification
	memoryBytes int64

	closed bool

	// spoolActive is set once the memory tier is full. All subsequent
	// notifications go to disk until the spool has been fully consumed, which
	// preserves FIFO ordering across both tiers.
	spoolActive bool
	spool       *notificationSpoolState

	// failedErr marks an unrecoverable spool read/decode failure. Waiters fail
	// fast instead of waiting for a sequence that will never complete.
	failedErr error
}

func notificationMessageSize(msg *anyMessage) int64 {
	size := int64(len(msg.Method) + len(msg.Params) + len(msg.Result) + 64)
	if msg.ID != nil {
		size += int64(len(*msg.ID))
	}
	return size
}

// enqueueNotification accepts a notification without waiting for the consumer.
// It uses memory until that tier is full, then appends to the bounded disk
// spool. Ordering is maintained because the in-memory tier is drained before
// any spooled record is read and because a full memory tier switches all later
// enqueues to the spool.
func (c *Connection) enqueueNotification(msg *anyMessage) error {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	return c.enqueueNotificationLocked(msg)
}

func (c *Connection) enqueueNotificationLocked(msg *anyMessage) error {
	if c.queue.closed || c.queue.failedErr != nil {
		return errNotificationQueueClosed
	}

	seq := c.lastEnqueuedNotificationSeq + 1
	queued := queuedNotification{
		seq:  seq,
		msg:  msg,
		size: notificationMessageSize(msg),
	}

	if !c.queue.spoolActive &&
		len(c.queue.memory) < c.opts.maxQueuedNotifications &&
		c.queue.memoryBytes+queued.size <= c.opts.maxQueuedNotificationBytes {
		c.queue.memory = append(c.queue.memory, queued)
		c.queue.memoryBytes += queued.size
		c.lastEnqueuedNotificationSeq = seq
		c.queueCond.Signal()
		return nil
	}

	if err := c.spoolNotificationLocked(queued); err != nil {
		return err
	}
	c.lastEnqueuedNotificationSeq = seq
	c.queueCond.Signal()
	return nil
}

// dequeueNotification blocks until a notification is available or the queue is
// closed and fully drained. The in-memory tier always wins over the spool.
func (c *Connection) dequeueNotification() (queuedNotification, bool, error) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	for {
		if c.queue.failedErr != nil {
			return queuedNotification{}, false, c.queue.failedErr
		}
		if queued, ok := c.popNotificationMemoryLocked(); ok {
			return queued, true, nil
		}
		if c.queue.spoolActive {
			queued, ok, err := c.dequeueSpoolNotificationLocked()
			if err != nil || ok {
				return queued, ok, err
			}
			continue
		}
		if c.queue.closed {
			return queuedNotification{}, false, nil
		}
		c.queueCond.Wait()
	}
}

func (c *Connection) dequeueSpoolNotificationLocked() (queuedNotification, bool, error) {
	spool := c.queue.spool
	if spool == nil || spool.pendingRecords == 0 {
		c.clearSpoolLocked("empty")
		return queuedNotification{}, false, nil
	}
	queued, err := c.readSpoolNotificationLocked()
	if err != nil {
		return queuedNotification{}, false, err
	}
	return queued, true, nil
}

func (c *Connection) popNotificationMemoryLocked() (queuedNotification, bool) {
	if len(c.queue.memory) == 0 {
		return queuedNotification{}, false
	}
	queued := c.queue.memory[0]
	c.queue.memory[0] = queuedNotification{}
	c.queue.memory = c.queue.memory[1:]
	c.queue.memoryBytes -= queued.size
	if len(c.queue.memory) == 0 {
		c.queue.memory = nil
		c.queue.memoryBytes = 0
	}
	return queued, true
}

func (c *Connection) completeNotification(seq uint64) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	// A spool failure can abort the queue while a handler is still in flight.
	// Its completion must not advance the sequence or panic after the queue has
	// been abandoned; waiters already observe failedErr.
	if c.queue.failedErr != nil {
		return
	}

	expectedSeq := c.completedNotificationSeq + 1
	if seq != expectedSeq {
		panic("notification sequence completed out of order")
	}
	c.completedNotificationSeq = seq
	if c.completedNotificationSeq > c.lastEnqueuedNotificationSeq {
		panic("completed notification sequence exceeded enqueued notification sequence")
	}
	c.notifyCond.Broadcast()
}

func (c *Connection) closeNotificationQueue() uint64 {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	c.queue.closed = true
	finalEnqueuedSeq := c.lastEnqueuedNotificationSeq
	if c.completedNotificationSeq > finalEnqueuedSeq {
		panic("completed notification sequence exceeded final enqueued sequence during shutdown")
	}
	c.notifyCond.Broadcast()
	c.queueCond.Broadcast()
	return finalEnqueuedSeq
}

// abortNotificationQueue discards accepted-but-unprocessed notifications after
// an unrecoverable spool failure. The connection is closing, so waiters are
// released with an error instead of waiting for a sequence that cannot be
// produced.
func (c *Connection) abortNotificationQueue(err error) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	c.abortNotificationQueueLocked(err)
}

func (c *Connection) abortNotificationQueueLocked(err error) {
	c.queue.failedErr = err
	c.queue.memory = nil
	c.queue.memoryBytes = 0
	c.queue.spoolActive = false
	c.clearSpoolLocked("queue aborted")
	// Do not advance completedNotificationSeq here: a handler may still be
	// running for an earlier record, and completeNotification intentionally
	// ignores its completion once failedErr is set. Waiters are released by
	// failedErr instead of by a fabricated completion.
	c.notifyCond.Broadcast()
	c.queueCond.Broadcast()
}
