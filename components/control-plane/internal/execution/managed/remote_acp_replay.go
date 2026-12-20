package managed

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type acpTranscriptFrame struct {
	Line        string `json:"line"`
	ShimFrameID uint64 `json:"shimFrameId,omitempty"`
}

type acpTranscript struct {
	output  acpOutputBuffer
	frameID uint64
	done    bool
	err     error
}

func (t *acpTranscript) result(opts RemoteACPOptions) NodeResult {
	result := NodeResult{
		NodeID: opts.Node.ID, Attempt: opts.Attempt, ACPSessionID: opts.ACPSessionID,
		OutputText: sanitizeNodeOutputText(opts.Sanitize, t.output.String()),
	}
	if t.done && t.err == nil {
		result.State = string(StateCompleted)
	}
	return result
}

func recoverACPTranscript(ctx context.Context, opts RemoteACPOptions) (*acpTranscript, error) {
	recovered := &acpTranscript{}
	if opts.ExistingPID == 0 || len(opts.Node.CommandOverride) != 0 {
		return recovered, nil
	}
	if opts.ACPSessionID == "" {
		return recovered, fmt.Errorf("recover ACP turn: session receipt is missing")
	}
	segments, err := opts.IndexStore.ListSegments(ctx, opts.WorkspaceID, opts.RunID, opts.Node.ID, opts.Attempt)
	if err != nil {
		return recovered, fmt.Errorf("load ACP transcript segments: %w", err)
	}
	if err := transcriptstore.Replay(ctx, opts.BlobSink, segments, 0, 0, func(record transcriptstore.EventRecord) error {
		return recovered.apply(record, opts)
	}); err != nil {
		return nil, fmt.Errorf("recover ACP transcript: %w", err)
	}
	return recovered, nil
}

func (t *acpTranscript) apply(record transcriptstore.EventRecord, opts RemoteACPOptions) error {
	if record.Kind != "acp.frame" {
		return nil
	}
	var frame acpTranscriptFrame
	if err := json.Unmarshal(record.Payload, &frame); err != nil {
		return err
	}
	if frame.ShimFrameID == 0 {
		return fmt.Errorf("existing ACP transcript is missing the shim frame identity")
	}
	if frame.ShimFrameID <= t.frameID {
		return nil
	}
	t.frameID = frame.ShimFrameID
	if record.Stream != "stdout" {
		return nil
	}
	rpc, ok := decodeACPRPC(frame.Line)
	if !ok {
		return nil
	}
	if rpc.Method == "session/update" {
		appendACPText(&t.output, rpc.Params, opts.ACPSessionID)
	}
	if strings.Trim(string(rpc.ID), "\"") == fmt.Sprint(acpPromptRequestID) {
		t.done = true
		if rpc.Error != nil {
			t.err = fmt.Errorf("ACP session/prompt rejected (%d): %s", rpc.Error.Code, sanitizeNodeOutputText(opts.Sanitize, rpc.Error.Message))
		} else {
			t.err = acpPromptOutcome(rpc.Result)
		}
	}
	return nil
}

// pendingShimReplay waits for the replay acknowledgement before projecting live
// updates. Already in-flight frames may precede the archived replay on the wire.
type pendingShimReplay struct {
	pending bool
	size    int
	frames  map[uint64]shimOutbound
}

func (r *pendingShimReplay) accept(frame shimOutbound) ([]shimOutbound, error) {
	if frame.Control == "replay_error" {
		return nil, fmt.Errorf("ACP shim replay unavailable: %s", frame.Error)
	}
	if !r.pending {
		return []shimOutbound{frame}, nil
	}
	if frame.Control == "replay_complete" {
		r.pending = false
		return r.orderedFrames(), nil
	}
	if frame.Control == "" && frame.FrameID != 0 {
		if r.frames == nil {
			r.frames = make(map[uint64]shimOutbound)
		}
		if _, seen := r.frames[frame.FrameID]; !seen {
			r.size += len(frame.Line)
			if r.size > 16<<20 || len(r.frames) >= 8192 {
				return nil, fmt.Errorf("ACP shim replay exceeded frame buffer")
			}
			r.frames[frame.FrameID] = frame
		}
	}
	return nil, nil
}

func (r *pendingShimReplay) orderedFrames() []shimOutbound {
	frames := make([]shimOutbound, 0, len(r.frames))
	for _, id := range slices.Sorted(maps.Keys(r.frames)) {
		frames = append(frames, r.frames[id])
	}
	r.frames = nil
	return frames
}
