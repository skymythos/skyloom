package managedrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

type streamKey struct {
	nodeID  string
	attempt int
}

type nodeProjectionState struct {
	sessionID  string
	runtimeID  string
	modelID    string
	nodePrompt string
	sawPrompt  bool
	lastPrompt string
	composer   *chatcontent.Composer
	messageID  string
	revision   uint64
}

type runEventProjector struct {
	blobs         transcriptstore.BlobSink
	mu            sync.Mutex
	nodes         map[string]managed.NodeSpec
	knownSessions map[string]string
	states        map[streamKey]*nodeProjectionState
}

func newRunEventProjector(rec managed.RunRecord, blobs transcriptstore.BlobSink) *runEventProjector {
	nodes := make(map[string]managed.NodeSpec, len(rec.Spec.Nodes))
	for _, n := range rec.Spec.Nodes {
		nodes[n.ID] = n
	}
	sessions := make(map[string]string, len(rec.Result.NodeSessions)+len(rec.Result.Nodes))
	for id, ns := range rec.Result.NodeSessions {
		if ns.ACPSessionID != "" {
			sessions[id] = ns.ACPSessionID
		}
	}
	for id, nr := range rec.Result.Nodes {
		if nr.ACPSessionID != "" && sessions[id] == "" {
			sessions[id] = nr.ACPSessionID
		}
	}
	return &runEventProjector{
		blobs:         blobs,
		nodes:         nodes,
		knownSessions: sessions,
		states:        make(map[streamKey]*nodeProjectionState),
	}
}

func (p *runEventProjector) stateLocked(nodeID string, attempt int) *nodeProjectionState {
	key := streamKey{nodeID: nodeID, attempt: attempt}
	if existing, ok := p.states[key]; ok {
		return existing
	}
	spec := p.nodes[nodeID]
	state := &nodeProjectionState{
		sessionID:  p.knownSessions[nodeID],
		runtimeID:  firstNonEmptyString(spec.RuntimeID, spec.Model.RuntimeID),
		modelID:    spec.Model.ModelID,
		nodePrompt: spec.Prompt,
	}
	p.states[key] = state
	return state
}

func (p *runEventProjector) projectRecord(
	ctx context.Context,
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
) (runnerport.Event, bool) {
	payload := p.resolveCASPayload(ctx, rec.Payload)
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.stateLocked(nodeID, attempt)

	switch rec.Kind {
	case managed.PromptEventKind:
		return projectPromptRecord(taskID, nodeID, attempt, rec, payload, state)
	case "acp.frame":
		return projectFrameRecord(taskID, nodeID, attempt, rec, payload, state)
	default:
		return rawSessionEvent(taskID, nodeID, attempt, rec, state.sessionID, payload), true
	}
}

func (p *runEventProjector) resolveCASPayload(ctx context.Context, raw []byte) []byte {
	if p.blobs == nil || !bytes.Contains(raw, []byte(`"cas_ref"`)) {
		return raw
	}
	decoded, err := transcriptstore.ReadCASOrSegment(ctx, p.blobs, string(raw))
	if err != nil || len(decoded) == 0 {
		return raw
	}
	return decoded
}

type acpFramePayload struct {
	Line   string `json:"line"`
	Stream string `json:"stream,omitempty"`
}

type acpRPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Params json.RawMessage `json:"params"`
}

func projectPromptRecord(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	payload []byte,
	state *nodeProjectionState,
) (runnerport.Event, bool) {
	var body managed.PromptRecordPayload
	if json.Unmarshal(payload, &body) != nil || strings.TrimSpace(body.Prompt) == "" {
		return runnerport.Event{}, false
	}
	state.sawPrompt = true
	state.lastPrompt = body.Prompt
	if body.SessionID != "" {
		state.sessionID = body.SessionID
	}
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.user_message",
		SessionID:     state.sessionID,
		Message:       body.Prompt,
		DataJSON:      marshalEventData(map[string]any{"kind": "message", "role": "user", "contentType": "text", "contentRole": "prompt"}),
	}), true
}

func projectFrameRecord(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	payload []byte,
	state *nodeProjectionState,
) (runnerport.Event, bool) {
	var frame acpFramePayload
	_ = json.Unmarshal(payload, &frame)
	stream := firstNonEmptyString(frame.Stream, rec.Stream)
	if frame.Line == "" {
		return rawSessionEvent(taskID, nodeID, attempt, rec, state.sessionID, payload), true
	}
	rpc, isRPC := decodeACPRPCEnvelope(frame.Line)
	if !isRPC {
		if stream == "stderr" {
			return runnerport.Event{}, false
		}
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1,
			EventType:     "session.assistant_message",
			SessionID:     state.sessionID,
			Message:       frame.Line,
			AgentName:     runtimeAgentLabel(state.runtimeID),
			DataJSON:      marshalEventData(map[string]any{"kind": "message", "role": "assistant", "contentType": "text"}),
		}), true
	}
	if rpc.Error != nil {
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1,
			EventType:     "session.turn.failed",
			SessionID:     state.sessionID,
			Summary:       rpc.Error.Message,
		}), true
	}
	if rpc.Method == "session/update" {
		return projectSessionNotification(taskID, nodeID, attempt, rec, state, rpc.Params)
	}
	return projectRPCResponse(taskID, nodeID, attempt, rec, state, rpc)
}

func projectRPCResponse(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	rpc acpRPCEnvelope,
) (runnerport.Event, bool) {
	switch strings.Trim(string(rpc.ID), " \"") {
	case "1":
		if !state.sawPrompt && strings.TrimSpace(state.nodePrompt) != "" {
			state.sawPrompt = true
			state.lastPrompt = state.nodePrompt
			return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
				SchemaVersion: 1,
				EventType:     "session.user_message",
				SessionID:     state.sessionID,
				Message:       state.nodePrompt,
				DataJSON:      marshalEventData(map[string]any{"kind": "message", "role": "user", "contentType": "text", "contentRole": "prompt"}),
			}), true
		}
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1,
			EventType:     "session.turn.started",
			SessionID:     state.sessionID,
			ModelID:       state.modelID,
			Runtime:       state.runtimeID,
		}), true
	case "2":
		var resp acp.NewSessionResponse
		if json.Unmarshal(rpc.Result, &resp) == nil && resp.SessionId != "" {
			state.sessionID = string(resp.SessionId)
			state.resetTurnContent(taskID, nodeID, attempt, rec.Seq)
		}
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1,
			EventType:     "session.started",
			SessionID:     state.sessionID,
			Runtime:       state.runtimeID,
			AgentName:     runtimeAgentLabel(state.runtimeID),
		}), true
	case "3":
		return projectPromptOutcome(taskID, nodeID, attempt, rec, state, rpc.Result), true
	default:
		return runnerport.Event{}, false
	}
}

func projectPromptOutcome(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	raw json.RawMessage,
) runnerport.Event {
	var resp acp.PromptResponse
	if err := json.Unmarshal(raw, &resp); err == nil {
		if resp.StopReason != "" && resp.StopReason != acp.StopReasonEndTurn && resp.StopReason != acp.StopReasonCancelled {
			return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
				SchemaVersion: 1,
				EventType:     "session.turn.failed",
				SessionID:     state.sessionID,
				Summary:       fmt.Sprintf("ACP turn stopped with reason %q", resp.StopReason),
			})
		}
		if summary := promptFailureSummary(resp.Meta); summary != "" {
			return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
				SchemaVersion: 1,
				EventType:     "session.turn.failed",
				SessionID:     state.sessionID,
				Summary:       summary,
			})
		}
	}
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.turn.completed",
		SessionID:     state.sessionID,
	})
}

func decodeACPRPCEnvelope(line string) (acpRPCEnvelope, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "{") {
		return acpRPCEnvelope{}, false
	}
	var rpc acpRPCEnvelope
	if json.Unmarshal([]byte(trimmed), &rpc) != nil {
		return acpRPCEnvelope{}, false
	}
	return rpc, rpc.JSONRPC == "2.0"
}

func newSessionRunnerEvent(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	session runnerport.SessionEvent,
) runnerport.Event {
	return runnerport.Event{
		TaskID:     taskID,
		Sequence:   rec.Seq,
		OccurredAt: rec.ObservedAt,
		Type:       runnerport.EventAgentSession,
		WorkNodeID: nodeID,
		Attempt:    clampAttemptUint32(attempt),
		Session:    &session,
	}
}

func rawSessionEvent(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	sessionID string,
	payload []byte,
) runnerport.Event {
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		EventType: rec.Kind,
		SessionID: sessionID,
		DataJSON:  payload,
	})
}

func runtimeAgentLabel(runtimeID string) string {
	if def, ok := agentruntime.Get(runtimeID); ok && def.Label != "" {
		return def.Label
	}
	return "Agent"
}
