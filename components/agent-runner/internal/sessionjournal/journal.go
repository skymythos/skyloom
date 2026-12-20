// Package sessionjournal implements an append-only, crash-safe JSON record log
// with cross-process single-writer locking, group commit and atomic batches.
//
// Records are framed with a version, length, monotonically increasing sequence
// and CRC32C checksums. A batch is the unit of atomic recovery: if a process
// dies while a batch is being written, Open truncates the whole incomplete
// batch. Corruption or a sequence gap in the middle of the log is rejected.
package sessionjournal

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const (
	// DefaultGroupCommitWindow is how long concurrent appends are collected
	// before one write and fsync.
	DefaultGroupCommitWindow = 5 * time.Millisecond
	// DefaultMaxRecordBytes limits a single payload.
	DefaultMaxRecordBytes = 16 << 20
	// DefaultMaxBatchRecords limits the number of payloads in one AppendBatch.
	DefaultMaxBatchRecords = 65536
	// DefaultMaxBatchBytes limits the total payload bytes in one AppendBatch.
	DefaultMaxBatchBytes = 64 << 20
	// DefaultMaxGroupBytes triggers an early flush of collected appends.
	DefaultMaxGroupBytes = 16 << 20
	// DefaultFileMode is used when Options.FileMode is zero.
	DefaultFileMode os.FileMode = 0o600
)

var (
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("sessionjournal: closed")
	// ErrLocked means another writer holds the instance lock.
	ErrLocked = errors.New("sessionjournal: locked by another writer")
	// ErrPoisoned means an earlier write or sync failed. The journal must be
	// closed and reopened; writes never report success after this error.
	ErrPoisoned = errors.New("sessionjournal: poisoned")
	// ErrCorrupt means framing, checksum or batch metadata is invalid.
	ErrCorrupt = errors.New("sessionjournal: corrupt log")
	// ErrSequenceGap means a requested or stored sequence is missing.
	ErrSequenceGap = errors.New("sessionjournal: sequence gap")
	// ErrUnsupportedVersion means the record format version is unknown.
	ErrUnsupportedVersion = errors.New("sessionjournal: unsupported format version")
	// ErrRecordTooLarge means one payload exceeds MaxRecordBytes.
	ErrRecordTooLarge = errors.New("sessionjournal: record too large")
	// ErrBatchTooLarge means a batch exceeds its record or byte limit.
	ErrBatchTooLarge = errors.New("sessionjournal: batch too large")
	// ErrEmptyBatch means AppendBatch received no payloads.
	ErrEmptyBatch = errors.New("sessionjournal: empty batch")
	// ErrUnsupportedPlatform is returned where unix flock is unavailable.
	ErrUnsupportedPlatform = errors.New("sessionjournal: unsupported platform")
	// ErrRewriteInProgress means an append raced with a Rewrite call. The
	// caller may retry after Rewrite completes.
	ErrRewriteInProgress = errors.New("sessionjournal: rewrite in progress")
)

// Options controls limits and group commit. Zero values use the defaults.
type Options struct {
	GroupCommitWindow time.Duration
	DisableGroupWait  bool
	UnsafeNoSync      bool
	MaxRecordBytes    int
	MaxBatchRecords   int
	MaxBatchBytes     int
	MaxGroupBytes     int
	FileMode          os.FileMode
}

// RecordPosition is the durable location of one appended payload.
type RecordPosition struct {
	Sequence uint64
	Offset   int64
}

// Record is one replayed payload.
type Record struct {
	Sequence uint64
	Offset   int64
	Payload  []byte
}

type journalState uint8

const (
	stateOpen journalState = iota
	stateClosing
	stateClosed
)

type hooks struct {
	sync  func(*os.File) error
	write func(*os.File, []byte) (int, error)
}

type appendRequest struct {
	payloads [][]byte
	done     chan appendResult
	bytes    int64
}

type appendResult struct {
	positions []RecordPosition
	err       error
}

// Journal is a single-writer append-only log. Append and AppendBatch may be
// called concurrently; Replay and Read may run concurrently with appends.
type Journal struct {
	file  *os.File
	lock  *os.File
	path  string
	opts  Options
	hooks hooks

	rewriteMu sync.Mutex
	ioMu      sync.RWMutex

	mu           sync.Mutex
	state        journalState
	poison       error
	closeErr     error
	nextSeq      uint64
	endOffset    int64
	rewriting    bool
	inflight     int
	drainCh      chan struct{}
	pending      []*appendRequest
	pendingBytes int64
	wake         chan struct{}
	done         chan struct{}
}

// Open opens or creates the journal at path, acquires a non-blocking
// cross-process exclusive flock and recovers a torn tail. It returns ErrLocked
// if another writer already holds the file. Different paths never contend.
func Open(path string, opts Options) (*Journal, error) {
	return openWithHooks(path, opts, defaultHooks())
}

func defaultHooks() hooks {
	return hooks{
		sync:  func(f *os.File) error { return f.Sync() },
		write: func(f *os.File, p []byte) (int, error) { return f.Write(p) },
	}
}

func resolveHooks(opts Options, h hooks) hooks {
	defaults := defaultHooks()
	if h.write == nil {
		h.write = defaults.write
	}
	if h.sync != nil {
		return h
	}
	if opts.UnsafeNoSync {
		h.sync = func(*os.File) error { return nil }
		return h
	}
	h.sync = defaults.sync
	return h
}

func openWithHooks(path string, opts Options, h hooks) (*Journal, error) {
	if path == "" {
		return nil, errors.New("sessionjournal: empty path")
	}
	canonical, err := canonicalJournalPath(path)
	if err != nil {
		return nil, fmt.Errorf("sessionjournal: resolve %s: %w", path, err)
	}
	path = canonical
	opts = opts.withDefaults()
	if err := opts.validate(); err != nil {
		return nil, err
	}
	h = resolveHooks(opts, h)
	f, lock, err := openLockedFiles(path, opts, h)
	if err != nil {
		return nil, err
	}
	j := &Journal{
		file:  f,
		lock:  lock,
		path:  path,
		opts:  opts,
		hooks: h,
		wake:  make(chan struct{}, 1),
		done:  make(chan struct{}),
	}
	if err := j.recover(); err != nil {
		closeJournalFiles(f, lock)
		return nil, err
	}
	go safego.Run("sessionjournal.commitLoop", j.commitLoop)
	return j, nil
}

func openLockedFiles(path string, opts Options, h hooks) (*os.File, *os.File, error) {
	lock, err := openLockSidecar(path)
	if err != nil {
		return nil, nil, err
	}
	if err := lockFile(lock); err != nil {
		closeJournalFiles(nil, lock)
		return nil, nil, err
	}
	created, err := dataFileMissing(path)
	if err != nil {
		closeJournalFiles(nil, lock)
		return nil, nil, err
	}
	f, err := openDataFile(path, os.O_CREATE|os.O_RDWR, opts.FileMode)
	if err != nil {
		closeJournalFiles(nil, lock)
		return nil, nil, err
	}
	if created {
		if err := syncDirectory(filepath.Dir(path), h.sync); err != nil {
			closeJournalFiles(f, lock)
			removeNewDataFile(path)
			return nil, nil, fmt.Errorf("sessionjournal: sync new journal directory: %w", err)
		}
	}
	return f, lock, nil
}

func dataFileMissing(path string) (bool, error) {
	// #nosec G304 G703 -- path is the canonical caller-provided journal path.
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("sessionjournal: stat %s: %w", path, err)
	}
	return false, nil
}

func removeNewDataFile(path string) {
	// #nosec G304 G703 -- cleanup of the canonical journal path just created.
	_ = os.Remove(path)
}

func closeJournalFiles(f, lock *os.File) {
	if f != nil {
		_ = f.Close()
	}
	if lock != nil {
		_ = unlockFile(lock)
		_ = lock.Close()
	}
}

func canonicalJournalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if dir, dirErr := filepath.EvalSymlinks(filepath.Dir(absolute)); dirErr == nil {
		return filepath.Join(dir, filepath.Base(absolute)), nil
	}
	return absolute, nil
}

func openLockSidecar(path string) (*os.File, error) {
	// #nosec G304 G703 -- the sidecar is derived from the caller's journal path.
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, DefaultFileMode)
	if err != nil {
		return nil, fmt.Errorf("sessionjournal: open lock %s: %w", path, err)
	}
	return f, nil
}

func openDataFile(path string, flag int, mode os.FileMode) (*os.File, error) {
	// #nosec G304 G703 -- Open's contract is to open the caller-provided path.
	f, err := os.OpenFile(path, flag, mode)
	if err != nil {
		return nil, fmt.Errorf("sessionjournal: open %s: %w", path, err)
	}
	return f, nil
}

func (o Options) withDefaults() Options {
	if !o.DisableGroupWait && o.GroupCommitWindow <= 0 {
		o.GroupCommitWindow = DefaultGroupCommitWindow
	}
	if o.MaxRecordBytes <= 0 {
		o.MaxRecordBytes = DefaultMaxRecordBytes
	}
	if o.MaxBatchRecords <= 0 {
		o.MaxBatchRecords = DefaultMaxBatchRecords
	}
	if o.MaxBatchBytes <= 0 {
		o.MaxBatchBytes = DefaultMaxBatchBytes
	}
	if o.MaxGroupBytes <= 0 {
		o.MaxGroupBytes = DefaultMaxGroupBytes
	}
	if o.FileMode == 0 {
		o.FileMode = DefaultFileMode
	}
	return o
}

func (o Options) validate() error {
	if o.MaxRecordBytes > math.MaxUint32 {
		return fmt.Errorf("sessionjournal: MaxRecordBytes %d exceeds frame limit", o.MaxRecordBytes)
	}
	if o.MaxBatchRecords > math.MaxUint32 {
		return fmt.Errorf("sessionjournal: MaxBatchRecords %d exceeds frame limit", o.MaxBatchRecords)
	}
	if o.MaxBatchBytes < o.MaxRecordBytes {
		return fmt.Errorf("sessionjournal: MaxBatchBytes %d is smaller than MaxRecordBytes %d",
			o.MaxBatchBytes, o.MaxRecordBytes)
	}
	return nil
}

// Append durably appends one payload. It returns only after the group
// containing the payload has been fsynced.
func (j *Journal) Append(payload []byte) (RecordPosition, error) {
	positions, err := j.AppendBatch([][]byte{payload})
	if err != nil {
		return RecordPosition{}, err
	}
	return positions[0], nil
}

// AppendBatch durably appends payloads as one atomic batch. The returned
// positions correspond to payloads. On recovery, an incomplete batch is
// truncated as a whole, so no prefix of it becomes visible. Payload slices
// must not be modified until the call returns.
func (j *Journal) AppendBatch(payloads [][]byte) ([]RecordPosition, error) {
	if len(payloads) == 0 {
		return nil, ErrEmptyBatch
	}
	req, err := j.newRequest(payloads)
	if err != nil {
		return nil, err
	}
	if err := j.enqueue(req); err != nil {
		return nil, err
	}
	defer j.finishAppend()
	res := <-req.done
	return res.positions, res.err
}

// AppendJSON is a convenience wrapper around AppendBatch for JSON payloads.
func (j *Journal) AppendJSON(payloads []json.RawMessage) ([]RecordPosition, error) {
	if len(payloads) == 0 {
		return nil, ErrEmptyBatch
	}
	raw := make([][]byte, len(payloads))
	for i := range payloads {
		raw[i] = payloads[i]
	}
	return j.AppendBatch(raw)
}

func (j *Journal) newRequest(payloads [][]byte) (*appendRequest, error) {
	if len(payloads) > j.opts.MaxBatchRecords {
		return nil, fmt.Errorf("%w: %d records exceeds limit %d",
			ErrBatchTooLarge, len(payloads), j.opts.MaxBatchRecords)
	}
	var total int64
	for _, payload := range payloads {
		if len(payload) > j.opts.MaxRecordBytes {
			return nil, fmt.Errorf("%w: %d bytes exceeds limit %d",
				ErrRecordTooLarge, len(payload), j.opts.MaxRecordBytes)
		}
		total += int64(len(payload))
	}
	if total > int64(j.opts.MaxBatchBytes) {
		return nil, fmt.Errorf("%w: %d bytes exceeds limit %d",
			ErrBatchTooLarge, total, j.opts.MaxBatchBytes)
	}
	return &appendRequest{
		payloads: payloads,
		done:     make(chan appendResult, 1),
		bytes:    total,
	}, nil
}

func (j *Journal) enqueue(req *appendRequest) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.poison != nil {
		return j.poison
	}
	if j.rewriting {
		return ErrRewriteInProgress
	}
	if j.state != stateOpen {
		return ErrClosed
	}
	j.inflight++
	j.pending = append(j.pending, req)
	j.pendingBytes += req.bytes
	j.signalLocked()
	return nil
}

func (j *Journal) finishAppend() {
	j.mu.Lock()
	j.inflight--
	if j.rewriting && j.inflight == 0 && j.drainCh != nil {
		close(j.drainCh)
		j.drainCh = nil
	}
	j.mu.Unlock()
}

// NextSequence returns the next durable sequence. An empty log returns 0.
func (j *Journal) NextSequence() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.nextSeq
}

// Close stops accepting appends, drains those already enqueued, closes the
// file and releases the lock. It is safe to call more than once.
func (j *Journal) Close() error {
	j.rewriteMu.Lock()
	defer j.rewriteMu.Unlock()

	j.mu.Lock()
	if j.state == stateClosed {
		err := j.closeErr
		j.mu.Unlock()
		return err
	}
	if j.state == stateOpen {
		j.state = stateClosing
		j.signalLocked()
	}
	j.mu.Unlock()

	<-j.done

	j.mu.Lock()
	defer j.mu.Unlock()
	return j.closeErr
}

func (j *Journal) signalLocked() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (j *Journal) signal() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}
