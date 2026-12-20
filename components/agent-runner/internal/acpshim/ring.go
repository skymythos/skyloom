// Package acpshim implements a stateless stdio frame shim with a bounded
// memory replay ring for resilient ACP connections over E2B envd HTTP/2 streams.
package acpshim

import (
	"errors"
	"fmt"
	"math"
	"sync"
)

const (
	// DefaultMaxFrames bounds how many recent stdout/stderr frames are retained for replay.
	DefaultMaxFrames = 2048
	// DefaultMaxBytes bounds retained replay buffer bytes (4 MiB).
	DefaultMaxBytes = 4 << 20
	// DefaultMaxLineBytes caps a single JSON-RPC line scanned from stdin or child stdout.
	DefaultMaxLineBytes = 8 << 20
)

var (
	// ErrInvalidConfig indicates invalid shim parameters or runtime selection.
	ErrInvalidConfig = errors.New("acpshim: invalid configuration")
	// ErrUnknownRuntime indicates the requested runtime ID is not in libraries/agentruntime.
	ErrUnknownRuntime = errors.New("acpshim: unknown agent runtime")
	// ErrFrameEvicted indicates the requested last_frame_id is older than the retained ring window.
	ErrFrameEvicted = errors.New("acpshim: requested frame_id already evicted from replay buffer")
	// ErrFutureFrameID indicates the caller asked to replay beyond the latest emitted frame.
	ErrFutureFrameID = errors.New("acpshim: requested frame_id exceeds latest emitted frame")
)

// BufferedFrame is a sequenced line stored in the replay ring.
type BufferedFrame struct {
	FrameID uint64 `json:"frame_id"`
	Stream  string `json:"stream"`
	Line    string `json:"line"`
}

// FrameRing stores recent outbound frames bounded by both frame count and total byte size.
type FrameRing struct {
	maxFrames int
	maxBytes  int

	mu         sync.Mutex
	frames     []BufferedFrame
	totalBytes int
	oldestID   uint64
	latestID   uint64
}

// NewFrameRing constructs a FrameRing enforcing maxFrames and maxBytes caps.
func NewFrameRing(maxFrames, maxBytes int) (*FrameRing, error) {
	if maxFrames <= 0 || maxBytes <= 0 {
		return nil, fmt.Errorf("%w: maxFrames and maxBytes must be positive", ErrInvalidConfig)
	}
	return &FrameRing{
		maxFrames: maxFrames,
		maxBytes:  maxBytes,
		oldestID:  1,
	}, nil
}

// Push assigns the next monotonic FrameID, retains the frame when it fits within maxBytes,
// and evicts oldest frames in FIFO order whenever capacity limits are exceeded.
func (r *FrameRing) Push(stream, line string) BufferedFrame {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.latestID++
	frame := BufferedFrame{
		FrameID: r.latestID,
		Stream:  stream,
		Line:    line,
	}

	lineLen := len(line)
	if lineLen > r.maxBytes {
		clear(r.frames)
		r.frames = r.frames[:0]
		r.totalBytes = 0
		r.oldestID = r.latestID + 1
		return frame
	}

	if len(r.frames) == 0 {
		r.oldestID = frame.FrameID
	}
	r.frames = append(r.frames, frame)
	r.totalBytes += lineLen
	r.evictOverflowLocked()
	return frame
}

// ReplayAfter returns all retained frames with FrameID > lastFrameID in strict order.
func (r *FrameRing) ReplayAfter(lastFrameID uint64) ([]BufferedFrame, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if lastFrameID > r.latestID {
		return nil, fmt.Errorf("%w: last=%d latest=%d", ErrFutureFrameID, lastFrameID, r.latestID)
	}
	if lastFrameID == r.latestID {
		return nil, nil
	}
	if lastFrameID+1 < r.oldestID {
		return nil, fmt.Errorf("%w: last=%d oldest=%d", ErrFrameEvicted, lastFrameID, r.oldestID)
	}

	offset := lastFrameID + 1 - r.oldestID
	if offset >= uint64(len(r.frames)) || offset > math.MaxInt {
		return nil, nil
	}
	start := int(offset)
	out := make([]BufferedFrame, len(r.frames)-start)
	copy(out, r.frames[start:])
	return out, nil
}

func (r *FrameRing) evictOverflowLocked() {
	evicted := 0
	for len(r.frames)-evicted > r.maxFrames || r.totalBytes > r.maxBytes {
		r.totalBytes -= len(r.frames[evicted].Line)
		evicted++
	}
	if evicted == 0 {
		return
	}
	remaining := len(r.frames) - evicted
	copy(r.frames, r.frames[evicted:])
	clear(r.frames[remaining:])
	r.frames = r.frames[:remaining]
	if remaining == 0 {
		r.oldestID = r.latestID + 1
		return
	}
	r.oldestID = r.frames[0].FrameID
}
