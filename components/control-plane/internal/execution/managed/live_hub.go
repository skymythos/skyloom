package managed

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

const (
	defaultRingCapacity   = 256
	defaultTerminalRunTTL = 2 * time.Minute
	defaultOrphanRunTTL   = 15 * time.Minute
	defaultSweepInterval  = 30 * time.Second
	liveHubShardCount     = 32
)

type subscriber struct {
	ch     chan LiveEvent
	closed bool
}

type runChannel struct {
	ring        []LiveEvent
	subscribers map[*subscriber]struct{}
	terminalAt  time.Time
	lastEventAt time.Time
}

type hubShard struct {
	mu        sync.Mutex
	runs      map[string]*runChannel
	lastSweep time.Time
}

// LiveHub provides low-latency in-memory event fanout and bounded recent-event replay per run.
type LiveHub struct {
	capacity      int
	terminalTTL   time.Duration
	orphanTTL     time.Duration
	sweepInterval time.Duration
	now           func() time.Time
	shards        [liveHubShardCount]hubShard
}

// NewLiveHub creates a LiveHub retaining up to ringCapacity recent events per run.
func NewLiveHub(ringCapacity int) *LiveHub {
	now := time.Now()
	hub := &LiveHub{
		capacity:      ringCapacity,
		terminalTTL:   defaultTerminalRunTTL,
		orphanTTL:     defaultOrphanRunTTL,
		sweepInterval: defaultSweepInterval,
		now:           time.Now,
	}
	for i := range hub.shards {
		hub.shards[i].runs = make(map[string]*runChannel)
		hub.shards[i].lastSweep = now
	}
	return hub
}

func (h *LiveHub) shardFor(key string) *hubShard {
	const (
		fnvOffset32 = 2166136261
		fnvPrime32  = 16777619
	)
	var hash uint32 = fnvOffset32
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= fnvPrime32
	}
	return &h.shards[hash&(liveHubShardCount-1)]
}

func (h *LiveHub) currentTime() time.Time {
	if h != nil && h.now != nil {
		return h.now()
	}
	return time.Now()
}

// Publish appends ev to the run ring and notifies active subscribers without blocking writers.
func (h *LiveHub) Publish(ev LiveEvent) {
	if h == nil {
		return
	}
	now := h.currentTime()
	k := runMapKey(ev.WorkspaceID, ev.RunID)
	shard := h.shardFor(k)
	shard.mu.Lock()
	defer shard.mu.Unlock()

	h.maybeSweepShardLocked(shard, now)
	rc := shard.runs[k]
	if rc == nil {
		rc = &runChannel{subscribers: make(map[*subscriber]struct{})}
		shard.runs[k] = rc
	}
	rc.lastEventAt = now
	h.appendToRingLocked(rc, ev)
	if ev.Kind == "run.terminal" {
		rc.terminalAt = now
	}
	notifySubscribersLocked(rc, ev)
}

func notifySubscribersLocked(rc *runChannel, ev LiveEvent) {
	for sub := range rc.subscribers {
		if sub.closed {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

func (h *LiveHub) appendToRingLocked(rc *runChannel, ev LiveEvent) {
	if len(rc.ring) >= h.capacity {
		drop := len(rc.ring) - h.capacity + 1
		copy(rc.ring, rc.ring[drop:])
		clear(rc.ring[len(rc.ring)-drop:])
		rc.ring = rc.ring[:len(rc.ring)-drop]
	}
	rc.ring = append(rc.ring, ev)
}

func (h *LiveHub) maybeSweepShardLocked(shard *hubShard, now time.Time) {
	if h.sweepInterval > 0 && !shard.lastSweep.IsZero() && now.Sub(shard.lastSweep) < h.sweepInterval {
		return
	}
	shard.lastSweep = now
	for k, rc := range shard.runs {
		if h.isChannelExpiredLocked(rc, now) {
			delete(shard.runs, k)
		}
	}
}

func (h *LiveHub) isChannelExpiredLocked(rc *runChannel, now time.Time) bool {
	if len(rc.subscribers) > 0 {
		return false
	}
	if !rc.terminalAt.IsZero() {
		return h.terminalTTL > 0 && now.Sub(rc.terminalAt) >= h.terminalTTL
	}
	return h.orphanTTL > 0 && !rc.lastEventAt.IsZero() && now.Sub(rc.lastEventAt) >= h.orphanTTL
}

// Subscribe replays recent buffered events after afterSeq and streams subsequent live events.
func (h *LiveHub) Subscribe(ctx context.Context, workspaceID, runID string, afterSeq uint64) (<-chan LiveEvent, func()) {
	k := runMapKey(workspaceID, runID)
	sub := &subscriber{ch: make(chan LiveEvent, h.capacity)}
	shard := h.shardFor(k)

	shard.mu.Lock()
	rc := shard.runs[k]
	if rc == nil {
		rc = &runChannel{
			subscribers: make(map[*subscriber]struct{}),
			lastEventAt: h.currentTime(),
		}
		shard.runs[k] = rc
	}
	for _, ev := range rc.ring {
		if ev.Seq > afterSeq || ev.Kind == "run.terminal" {
			sub.ch <- ev
		}
	}
	rc.subscribers[sub] = struct{}{}
	shard.mu.Unlock()

	var closeOnce sync.Once
	detach := func() {
		closeOnce.Do(func() {
			h.removeSubscriber(k, sub)
		})
	}
	stopWatch := context.AfterFunc(ctx, detach)
	cancel := func() {
		stopWatch()
		detach()
	}
	return sub.ch, cancel
}

func (h *LiveHub) removeSubscriber(k string, sub *subscriber) {
	shard := h.shardFor(k)
	now := h.currentTime()
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if cur := shard.runs[k]; cur != nil {
		delete(cur.subscribers, sub)
		if h.isChannelExpiredLocked(cur, now) {
			delete(shard.runs, k)
		}
	}
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
}

// DropRun discards buffered live state after a run finishes and persists to S3.
func (h *LiveHub) DropRun(workspaceID, runID string) {
	if h == nil {
		return
	}
	k := runMapKey(workspaceID, runID)
	shard := h.shardFor(k)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	rc := shard.runs[k]
	if rc == nil {
		return
	}
	for sub := range rc.subscribers {
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
	}
	delete(shard.runs, k)
}

type chatLiveToolSnapshot struct {
	title  string
	status string
}

type chatLiveActivityPayload struct {
	Kind    string `json:"kind"`
	Stream  string `json:"stream"`
	Payload string `json:"payload"`
}

type chatLiveForwarder struct {
	seq     uint64
	secrets []string
	tools   map[string]chatLiveToolSnapshot
}

func ForwardChatLiveEvents(
	ctx context.Context,
	ch <-chan LiveEvent,
	secrets []string,
	emit func(context.Context, string, json.RawMessage),
) {
	state := &chatLiveForwarder{secrets: secrets, tools: make(map[string]chatLiveToolSnapshot)}
	for ev := range ch {
		state.forwardOne(ctx, ev, emit)
	}
}

func (f *chatLiveForwarder) forwardOne(ctx context.Context, ev LiveEvent, emit func(context.Context, string, json.RawMessage)) {
	if ev.Kind == "run.terminal" || ev.Kind == "acp.prompt" || emit == nil || len(ev.Payload) == 0 {
		return
	}
	if ev.Kind == "acp.frame" {
		f.forwardACPFrame(ctx, ev, emit)
		return
	}
	data, err := json.Marshal(chatLiveActivityPayload{
		Kind:    ev.Kind,
		Stream:  ev.Stream,
		Payload: redactChatLiveText(string(ev.Payload), f.secrets),
	})
	if err == nil {
		emit(ctx, "tool.activity", data)
	}
}

func (f *chatLiveForwarder) forwardACPFrame(ctx context.Context, ev LiveEvent, emit func(context.Context, string, json.RawMessage)) {
	notif, ok := parseLiveACPNotification(ev)
	if !ok {
		return
	}
	event, ok := f.projectSessionUpdate(notif.Update)
	if !ok {
		return
	}
	if raw, err := json.Marshal(event); err == nil {
		emit(ctx, "agent.acp", raw)
	}
}

func parseLiveACPNotification(ev LiveEvent) (acp.SessionNotification, bool) {
	if ev.Stream != "" && ev.Stream != "stdout" {
		return acp.SessionNotification{}, false
	}
	line := extractLiveACPLine(ev.Payload)
	if !strings.HasPrefix(line, "{") {
		return acp.SessionNotification{}, false
	}
	var rpc acpRPCMsg
	if json.Unmarshal([]byte(line), &rpc) != nil || rpc.JSONRPC != "2.0" || rpc.Method != "session/update" {
		return acp.SessionNotification{}, false
	}
	var notif acp.SessionNotification
	if json.Unmarshal(rpc.Params, &notif) != nil {
		return acp.SessionNotification{}, false
	}
	return notif, true
}

func extractLiveACPLine(payload []byte) string {
	var envelope struct {
		Line string `json:"line"`
	}
	if json.Unmarshal(payload, &envelope) == nil && envelope.Line != "" {
		return strings.TrimSpace(envelope.Line)
	}
	return strings.TrimSpace(string(payload))
}

func (f *chatLiveForwarder) projectSessionUpdate(u acp.SessionUpdate) (native.Event, bool) {
	if text := extractTextChunk(u.AgentMessageChunk); text != "" {
		f.seq++
		return native.Event{Sequence: f.seq, Kind: "message", Text: redactChatLiveText(text, f.secrets)}, true
	}
	if text := extractThoughtChunk(u.AgentThoughtChunk); text != "" {
		f.seq++
		return native.Event{Sequence: f.seq, Kind: "thought", Text: redactChatLiveText(text, f.secrets)}, true
	}
	if u.ToolCall != nil {
		return f.projectToolCall(u.ToolCall), true
	}
	if u.ToolCallUpdate != nil {
		return f.projectToolCallUpdate(u.ToolCallUpdate), true
	}
	return native.Event{}, false
}

func extractTextChunk(chunk *acp.SessionUpdateAgentMessageChunk) string {
	if chunk == nil || chunk.Content.Text == nil {
		return ""
	}
	return chunk.Content.Text.Text
}

func extractThoughtChunk(chunk *acp.SessionUpdateAgentThoughtChunk) string {
	if chunk == nil || chunk.Content.Text == nil {
		return ""
	}
	return chunk.Content.Text.Text
}

func (f *chatLiveForwarder) projectToolCall(u *acp.SessionUpdateToolCall) native.Event {
	f.seq++
	id := string(u.ToolCallId)
	snap := chatLiveToolSnapshot{title: redactChatLiveText(u.Title, f.secrets), status: string(u.Status)}
	f.tools[id] = snap
	return native.Event{Sequence: f.seq, Kind: "tool", ToolID: id, Title: snap.title, Status: snap.status}
}

func (f *chatLiveForwarder) projectToolCallUpdate(u *acp.SessionToolCallUpdate) native.Event {
	f.seq++
	id := string(u.ToolCallId)
	snap := f.tools[id]
	if u.Title != nil {
		snap.title = redactChatLiveText(*u.Title, f.secrets)
	}
	if u.Status != nil {
		snap.status = string(*u.Status)
	}
	f.tools[id] = snap
	return native.Event{Sequence: f.seq, Kind: "tool", ToolID: id, Title: snap.title, Status: snap.status}
}

func CollectChatLiveSecrets(prepared native.RunRequest, spec RunSpec) []string {
	seen := make(map[string]struct{})
	add := func(value string) {
		if trimmed := strings.TrimSpace(value); len(trimmed) >= 6 {
			seen[trimmed] = struct{}{}
		}
	}
	add(prepared.Model.APIKey)
	addPreparedChatSecrets(prepared, add)
	for _, node := range spec.Nodes {
		for _, sec := range collectRunSecrets(node.Model.APIKey, "", node.Materialize) {
			seen[sec] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for secret := range seen {
		out = append(out, secret)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func addPreparedChatSecrets(prepared native.RunRequest, add func(string)) {
	for _, srv := range prepared.MCPServers {
		for _, h := range srv.Headers {
			addAuthHeaderSecret(h.Value, add)
		}
	}
	for _, cli := range prepared.LarkCLI {
		add(cli.Token)
	}
	if prepared.SessionTools == nil {
		return
	}
	for _, h := range prepared.SessionTools.Authorization.Headers {
		addAuthHeaderSecret(h.Value, add)
	}
}

func redactChatLiveText(text string, secrets []string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}
