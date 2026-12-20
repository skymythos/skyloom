package transcriptstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync"
)

// MemoryBlobSink is a concurrency-safe in-memory BlobSink for tests and local development.
type MemoryBlobSink struct {
	mu      sync.RWMutex
	objects map[string][]byte
	putErr  error
}

// NewMemoryBlobSink returns an initialized MemoryBlobSink.
func NewMemoryBlobSink() *MemoryBlobSink {
	return &MemoryBlobSink{objects: make(map[string][]byte)}
}

// SetPutError injects a failure returned by subsequent PutSegment calls (useful in tests).
func (m *MemoryBlobSink) SetPutError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putErr = err
}

// PutSegment stores an immutable copy of body under objectKey.
func (m *MemoryBlobSink) PutSegment(ctx context.Context, objectKey string, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.putErr != nil {
		return m.putErr
	}
	m.objects[objectKey] = bytes.Clone(body)
	return nil
}

// GetSegment returns a reader over a copy of the stored object bytes.
func (m *MemoryBlobSink) GetSegment(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	raw, ok := m.objects[objectKey]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrObjectNotFound, objectKey)
	}
	return io.NopCloser(bytes.NewReader(bytes.Clone(raw))), nil
}

// HeadObject inspects existence and size of an uploaded object in MemoryBlobSink.
func (m *MemoryBlobSink) HeadObject(ctx context.Context, objectKey string) (int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	raw, ok := m.objects[objectKey]
	if !ok {
		return 0, false, nil
	}
	return int64(len(raw)), true, nil
}

// Keys returns the list of stored object keys for test assertions.
func (m *MemoryBlobSink) Keys() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.objects))
	for k := range m.objects {
		out = append(out, k)
	}
	return out
}

// MemoryIndexStore is an in-memory IndexStore enforcing writer_epoch CAS fencing per run.
type MemoryIndexStore struct {
	mu           sync.Mutex
	activeEpochs map[string]uint64
	segments     []SegmentMeta
}

// NewMemoryIndexStore returns an initialized MemoryIndexStore.
func NewMemoryIndexStore() *MemoryIndexStore {
	return &MemoryIndexStore{activeEpochs: make(map[string]uint64)}
}

// FenceRun advances the authoritative writer_epoch for (workspaceID, runID), fencing older writers.
func (s *MemoryIndexStore) FenceRun(workspaceID, runID string, epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := workspaceID + "\x00" + runID
	if epoch > s.activeEpochs[k] {
		s.activeEpochs[k] = epoch
	}
}

// CommitSegment appends meta iff meta.Key.WriterEpoch >= the active authoritative epoch for the run.
func (s *MemoryIndexStore) CommitSegment(ctx context.Context, meta SegmentMeta) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := meta.Key.WorkspaceID + "\x00" + meta.Key.RunID
	active := s.activeEpochs[k]
	if meta.Key.WriterEpoch < active {
		return fmt.Errorf("%w: segment epoch %d < active epoch %d", ErrStaleEpoch, meta.Key.WriterEpoch, active)
	}
	s.activeEpochs[k] = meta.Key.WriterEpoch
	s.segments = append(s.segments, meta)
	return nil
}

// ListSegments returns all committed SegmentMeta matching the given run/node/attempt.
func (s *MemoryIndexStore) ListSegments(ctx context.Context, workspaceID, runID, nodeID string, attempt int) ([]SegmentMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []SegmentMeta
	for _, seg := range s.segments {
		if seg.Key.WorkspaceID == workspaceID &&
			seg.Key.RunID == runID &&
			seg.Key.NodeID == nodeID &&
			seg.Key.Attempt == attempt {
			out = append(out, seg)
		}
	}
	return out, nil
}
