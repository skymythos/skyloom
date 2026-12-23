package autopilotim

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	acp "github.com/coder/acp-go-sdk"
)

const (
	maxTrackedActivities   = 24
	maxTrackedThoughtBytes = 12 * 1024
)

type trackedActivity struct {
	id        string
	kind      string
	name      string
	state     string
	startedAt time.Time
	elapsedMs *int64
}

type acpStreamTracker struct {
	mu               sync.Mutex
	lastSeq          uint64
	segments         []string
	sawToolInCurrent bool
	thoughtBuf       strings.Builder
	activities       []trackedActivity
	activityIdx      map[string]int
	contextUsage     *imgateway.AssistantContextUsage
	cost             *llmcost.Breakdown
}

func newACPStreamTracker(baseCursorSeq uint64) *acpStreamTracker {
	return &acpStreamTracker{
		lastSeq:     baseCursorSeq,
		segments:    []string{""},
		activityIdx: make(map[string]int),
	}
}

func (t *acpStreamTracker) Accept(ev managed.LiveEvent, now time.Time) (changed bool, activityChanged bool) {
	if t == nil {
		return false, false
	}
	note, ok := decodeACPSessionUpdate(ev)
	if !ok {
		return false, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if ev.Seq > 0 && ev.Seq <= t.lastSeq {
		return false, false
	}
	t.lastSeq = max(t.lastSeq, ev.Seq)
	return t.applyNotificationLocked(note, now)
}

func decodeACPSessionUpdate(ev managed.LiveEvent) (acp.SessionNotification, bool) {
	if ev.Kind != "acp.frame" || ev.Stream != "stdout" {
		return acp.SessionNotification{}, false
	}
	var frame struct {
		Line string `json:"line"`
	}
	if json.Unmarshal(ev.Payload, &frame) != nil || strings.TrimSpace(frame.Line) == "" {
		return acp.SessionNotification{}, false
	}
	var rpc struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal([]byte(frame.Line), &rpc) != nil || rpc.Method != "session/update" {
		return acp.SessionNotification{}, false
	}
	var note acp.SessionNotification
	if json.Unmarshal(rpc.Params, &note) != nil {
		return acp.SessionNotification{}, false
	}
	return note, true
}

func (t *acpStreamTracker) applyNotificationLocked(note acp.SessionNotification, now time.Time) (changed bool, activityChanged bool) {
	if text := messageChunkText(note); text != "" {
		t.appendMessageChunkLocked(text)
		changed = true
	}
	if text := thoughtChunkText(note); text != "" && t.thoughtBuf.Len() < maxTrackedThoughtBytes {
		t.thoughtBuf.WriteString(text)
		changed = true
	}
	if tc := note.Update.ToolCall; tc != nil {
		t.markToolBoundaryLocked()
		if t.upsertActivityLocked(string(tc.ToolCallId), toolKindLabel(tc.Kind), strings.TrimSpace(tc.Title), mapToolCallStatus(tc.Status), now) {
			changed, activityChanged = true, true
		}
	}
	if tu := note.Update.ToolCallUpdate; tu != nil {
		t.markToolBoundaryLocked()
		if t.applyToolCallUpdateLocked(tu, now) {
			changed, activityChanged = true, true
		}
	}
	if usage := note.Update.UsageUpdate; usage != nil {
		t.applyUsageUpdateLocked(usage)
		changed, activityChanged = true, true
	}
	return changed, activityChanged
}

func messageChunkText(note acp.SessionNotification) string {
	if chunk := note.Update.AgentMessageChunk; chunk != nil && chunk.Content.Text != nil {
		return chunk.Content.Text.Text
	}
	return ""
}

func thoughtChunkText(note acp.SessionNotification) string {
	if thought := note.Update.AgentThoughtChunk; thought != nil && thought.Content.Text != nil {
		return thought.Content.Text.Text
	}
	return ""
}

func (t *acpStreamTracker) appendMessageChunkLocked(text string) {
	if t.sawToolInCurrent && strings.TrimSpace(t.segments[len(t.segments)-1]) != "" {
		t.segments = append(t.segments, "")
	}
	t.sawToolInCurrent = false
	t.segments[len(t.segments)-1] += text
}

func (t *acpStreamTracker) markToolBoundaryLocked() {
	if strings.TrimSpace(t.segments[len(t.segments)-1]) != "" {
		t.sawToolInCurrent = true
	}
}

func (t *acpStreamTracker) applyToolCallUpdateLocked(tu *acp.SessionToolCallUpdate, now time.Time) bool {
	kind, name, state := "", "", ""
	if tu.Kind != nil {
		kind = toolKindLabel(*tu.Kind)
	}
	if tu.Title != nil {
		name = strings.TrimSpace(*tu.Title)
	}
	if tu.Status != nil {
		state = mapToolCallStatus(*tu.Status)
	}
	return t.upsertActivityLocked(string(tu.ToolCallId), kind, name, state, now)
}

func (t *acpStreamTracker) applyUsageUpdateLocked(usage *acp.SessionUsageUpdate) {
	used := int64(usage.Used)
	var capPtr *int64
	if usage.Size > 0 {
		capVal := int64(usage.Size)
		capPtr = &capVal
	}
	t.contextUsage = &imgateway.AssistantContextUsage{
		UsedTokens:     &used,
		CapacityTokens: capPtr,
	}
	if usage.Cost != nil && usage.Cost.Amount > 0 && strings.EqualFold(strings.TrimSpace(usage.Cost.Currency), "USD") {
		t.cost = &llmcost.Breakdown{
			Status:    llmcost.StatusComplete,
			Available: true,
			Source:    "runtime_reported",
			TotalUSD:  usage.Cost.Amount,
		}
	}
}

func (t *acpStreamTracker) upsertActivityLocked(id, kind, name, state string, now time.Time) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	if kind == "" {
		kind = "tool"
	}
	if state == "" {
		state = "started"
	}
	if idx, ok := t.activityIdx[id]; ok {
		return updateExistingActivityLocked(&t.activities[idx], kind, name, state, now)
	}
	return t.appendNewActivityLocked(id, kind, name, state, now)
}

func updateExistingActivityLocked(act *trackedActivity, kind, name, state string, now time.Time) bool {
	updated := false
	if name != "" && act.name != name {
		act.name = name
		updated = true
	}
	if kind != "tool" && act.kind != kind {
		act.kind = kind
		updated = true
	}
	if state != "" && act.state != state {
		act.state = state
		finishActivityIfTerminal(act, state, now)
		updated = true
	}
	return updated
}

func finishActivityIfTerminal(act *trackedActivity, state string, now time.Time) {
	if !isTerminalActivityState(state) || act.elapsedMs != nil {
		return
	}
	if act.startedAt.IsZero() || now.Before(act.startedAt) {
		return
	}
	ms := now.Sub(act.startedAt).Milliseconds()
	act.elapsedMs = &ms
}

func (t *acpStreamTracker) appendNewActivityLocked(id, kind, name, state string, now time.Time) bool {
	if len(t.activities) >= maxTrackedActivities {
		return false
	}
	if name == "" {
		name = id
	}
	act := trackedActivity{
		id:        id,
		kind:      kind,
		name:      name,
		state:     state,
		startedAt: now,
	}
	if isTerminalActivityState(state) {
		zero := int64(0)
		act.elapsedMs = &zero
	}
	t.activityIdx[id] = len(t.activities)
	t.activities = append(t.activities, act)
	return true
}

func isTerminalActivityState(state string) bool {
	return state == "completed" || state == "failed"
}

func (t *acpStreamTracker) StreamingText() string {
	if t == nil {
		return "正在思考…"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if parts := t.nonEmptySegmentsLocked(); len(parts) > 0 {
		return strings.Join(parts, "\n\n")
	}
	if len(t.activities) > 0 {
		return "正在调用工具…"
	}
	return "正在思考…"
}

func (t *acpStreamTracker) FinalTextAndNotes(fallback string) (string, string) {
	if t == nil {
		return strings.TrimSpace(fallback), ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	parts := t.nonEmptySegmentsLocked()
	if len(parts) == 0 {
		return strings.TrimSpace(fallback), ""
	}
	if len(parts) >= 2 && len(t.activities) > 0 {
		return parts[len(parts)-1], strings.Join(parts[:len(parts)-1], "\n\n")
	}
	return strings.Join(parts, "\n\n"), ""
}

func (t *acpStreamTracker) nonEmptySegmentsLocked() []string {
	var parts []string
	for _, seg := range t.segments {
		if trimmed := strings.TrimSpace(seg); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}

func (t *acpStreamTracker) BuildInsights(model string, elapsedMs int64, runUsage, baseUsage managed.ModelUsage, processNotes string) *imgateway.AssistantInsights {
	insights := &imgateway.AssistantInsights{
		Model:  strings.TrimSpace(model),
		Tokens: deltaTokenUsage(runUsage, baseUsage),
	}
	if elapsedMs >= 0 {
		e := elapsedMs
		insights.ElapsedMillis = &e
	}
	if t == nil {
		return insights
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	insights.ThinkingSummary = t.buildThinkingSummaryLocked(processNotes)
	insights.Activities, insights.ToolMillis = t.buildActivitiesLocked()
	insights.Context = t.cloneContextLocked()
	if t.cost != nil {
		cp := *t.cost
		insights.Cost = &cp
	}
	return insights
}

func (t *acpStreamTracker) buildThinkingSummaryLocked(processNotes string) string {
	var parts []string
	if trimmed := strings.TrimSpace(processNotes); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if trimmed := strings.TrimSpace(t.thoughtBuf.String()); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if len(parts) == 0 {
		return ""
	}
	return truncateUTF8Bytes(strings.Join(parts, "\n\n"), 4096)
}

func (t *acpStreamTracker) buildActivitiesLocked() ([]imgateway.AssistantActivityView, *int64) {
	if len(t.activities) == 0 {
		return nil, nil
	}
	out := make([]imgateway.AssistantActivityView, 0, len(t.activities))
	var toolTotal int64
	var hasToolDuration bool
	for _, act := range t.activities {
		var elapsedPtr *int64
		if act.elapsedMs != nil {
			v := *act.elapsedMs
			elapsedPtr = &v
			toolTotal += v
			hasToolDuration = true
		}
		out = append(out, imgateway.AssistantActivityView{
			ID:            act.id,
			Kind:          act.kind,
			Name:          act.name,
			State:         act.state,
			ElapsedMillis: elapsedPtr,
		})
	}
	if !hasToolDuration {
		return out, nil
	}
	return out, &toolTotal
}

func (t *acpStreamTracker) cloneContextLocked() *imgateway.AssistantContextUsage {
	if t.contextUsage == nil {
		return nil
	}
	cp := *t.contextUsage
	if t.contextUsage.UsedTokens != nil {
		v := *t.contextUsage.UsedTokens
		cp.UsedTokens = &v
	}
	if t.contextUsage.CapacityTokens != nil {
		v := *t.contextUsage.CapacityTokens
		cp.CapacityTokens = &v
	}
	return &cp
}

func deltaTokenUsage(cur, base managed.ModelUsage) *imgateway.AssistantTokenUsage {
	sub := func(a, b uint64) uint64 {
		if a >= b {
			return a - b
		}
		return a
	}
	in := positiveInt64Ptr(sub(cur.InputTokens, base.InputTokens))
	out := positiveInt64Ptr(sub(cur.OutputTokens, base.OutputTokens))
	cr := positiveInt64Ptr(sub(cur.CacheReadTokens, base.CacheReadTokens))
	cw := positiveInt64Ptr(sub(cur.CacheWriteTokens, base.CacheWriteTokens))
	if in == nil && out == nil && cr == nil && cw == nil {
		return nil
	}
	return &imgateway.AssistantTokenUsage{
		Input:      in,
		Output:     out,
		CacheRead:  cr,
		CacheWrite: cw,
	}
}

func positiveInt64Ptr(v uint64) *int64 {
	if v == 0 {
		return nil
	}
	clamped := int64(min(v, math.MaxInt64))
	return &clamped
}

func mapToolCallStatus(status acp.ToolCallStatus) string {
	switch status {
	case acp.ToolCallStatusCompleted:
		return "completed"
	case acp.ToolCallStatusFailed:
		return "failed"
	default:
		return "started"
	}
}

func toolKindLabel(kind acp.ToolKind) string {
	if s := strings.TrimSpace(string(kind)); s != "" {
		return s
	}
	return "tool"
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.TrimSpace(s[:end]) + "…"
}
