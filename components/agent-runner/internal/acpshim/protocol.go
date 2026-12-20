package acpshim

import (
	"encoding/json"
	"strings"
	"sync"
)

const defaultClientDedupeCapacity = 4096

// OutboundEnvelope wraps child output or shim control notifications written to host stdout.
type OutboundEnvelope struct {
	FrameID uint64 `json:"frame_id,omitempty"`
	Stream  string `json:"stream,omitempty"`
	Line    string `json:"line,omitempty"`
	Control string `json:"control,omitempty"`
	Error   string `json:"error,omitempty"`
}

// InboundEnvelope carries either a replay control directive or a deduplicated child stdin line.
type InboundEnvelope struct {
	ShimOp        string `json:"_shim_op,omitempty"`
	LastFrameID   uint64 `json:"last_frame_id,omitempty"`
	ClientFrameID uint64 `json:"client_frame_id,omitempty"`
	Line          string `json:"line,omitempty"`
}

// DecodeInboundLine detects whether raw is a shim control/dedup envelope or a plain ACP line.
func DecodeInboundLine(raw string) (InboundEnvelope, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return InboundEnvelope{Line: raw}, false
	}
	var env InboundEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return InboundEnvelope{Line: raw}, false
	}
	if env.ShimOp == "" && env.ClientFrameID == 0 {
		return InboundEnvelope{Line: raw}, false
	}
	return env, true
}

// clientDeduper records recently forwarded client_frame_id values to drop reconnect duplicates.
type clientDeduper struct {
	capacity int
	mu       sync.Mutex
	seen     map[uint64]struct{}
	order    []uint64
}

func newClientDeduper(capacity int) *clientDeduper {
	if capacity <= 0 {
		capacity = defaultClientDedupeCapacity
	}
	return &clientDeduper{
		capacity: capacity,
		seen:     make(map[uint64]struct{}, capacity),
	}
}

// Accept returns true if id has not been processed recently (id == 0 is always accepted).
func (d *clientDeduper) Accept(id uint64) bool {
	if id == 0 {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, exists := d.seen[id]; exists {
		return false
	}
	if len(d.order) >= d.capacity {
		oldest := d.order[0]
		copy(d.order, d.order[1:])
		d.order[len(d.order)-1] = id
		delete(d.seen, oldest)
	} else {
		d.order = append(d.order, id)
	}
	d.seen[id] = struct{}{}
	return true
}
