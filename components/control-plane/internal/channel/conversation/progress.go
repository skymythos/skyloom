package conversation

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const ChecklistPending = imgateway.ChecklistPending
const ChecklistInProgress = imgateway.ChecklistInProgress
const ChecklistCompleted = imgateway.ChecklistCompleted

// progressThrottle is the shortest interval between two patches of one card.
// A long Turn emits plan and tool events far faster than a member can read,
// and Lark rate-limits message updates per message.
const progressThrottle = 3 * time.Second

const (
	progressItemLimit  = 20
	progressTextLimit  = 120
	progressToolLookup = 5
)

type ChecklistItem = imgateway.ChecklistItem

type ProgressKey = imgateway.ProgressKey

type ProgressCard = imgateway.ProgressCard

// ProgressSnapshot is one computed card state of one Turn, ready to be
// upserted into the outbox.
type ProgressSnapshot struct {
	Locator        ThreadLocator
	ConversationID string
	TurnID         string
	Card           ProgressCard
	// Sequence is the last native session event the card reflects. It is kept
	// for operators: two relay workers computing the same digest converge.
	Sequence uint64
}

func (snapshot ProgressSnapshot) Valid() bool { return snapshot.valid() }

func (snapshot ProgressSnapshot) valid() bool {
	return snapshot.Locator.valid() && strings.TrimSpace(snapshot.ConversationID) != "" && strings.TrimSpace(snapshot.TurnID) != ""
}

// Key returns the card identity of the snapshot's Turn.
func (snapshot ProgressSnapshot) Key() ProgressKey {
	return ProgressKey{Provider: snapshot.Locator.Provider, TenantID: snapshot.Locator.TenantID, TurnID: snapshot.TurnID}
}

// ProgressCandidate is one Turn's raw progress facts as projected by the
// store. PlanEvent and ToolEvents are native session (ACP) event frames; the
// relay decodes them so the SQL stays a projection.
type ProgressCandidate struct {
	Locator        ThreadLocator
	AssistantName  string
	ConversationID string
	TurnID         string
	TurnStatus     string
	FailureMessage string
	// FailureCode is the Workspace Agent failure code of a failed Turn, so the
	// card's terminal line reads the same as the text reply: a quota refusal
	// says 已超出配额 instead of quoting the internal message.
	FailureCode string
	StartedAt   time.Time
	CompletedAt *time.Time
	// PlanEvent is the newest plan frame of the Turn, ToolEvents the newest
	// tool frames (newest first, bounded).
	PlanEvent  json.RawMessage
	ToolEvents []json.RawMessage
	// CardMessageID is empty until the card has been posted once.
	CardMessageID string
	Sequence      uint64
	Answer        string
	Permission    *CardPermission
	Question      *CardQuestion
	ActionContext *CardActionContext
}

// acpFrame is the subset of one native session event the card needs.
type acpFrame struct {
	Kind   string `json:"kind"`
	ToolID string `json:"toolId"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Text   string `json:"text"`
	Data   struct {
		Entries []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"entries"`
	} `json:"data"`
}

// IsMCPStartupNoise reports a tool frame that only records a deferred MCP
// discovery teardown. Codex 0.147 defers MCP tool discovery and closes the
// handshake connection immediately, and codex-acp reports that normal
// shutdown as a failed `mcp_startup.<name>` tool call (see design §12.y).
// It is not a member-visible failure and must never reach a card or a reply.
func IsMCPStartupNoise(toolID, title string) bool {
	if strings.HasPrefix(strings.TrimSpace(toolID), "mcp_startup.") {
		return true
	}
	title = strings.TrimSpace(title)
	return strings.HasPrefix(title, "mcp__") && strings.HasSuffix(title, "__startup")
}

// SanitizeFailureMessage removes the same deferred-MCP startup noise from a
// stored failure message. An empty result makes the caller fall back to the
// generic failure line instead of quoting a cancelled startup.
func SanitizeFailureMessage(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "startup was cancelled") && !strings.Contains(trimmed, "startup was canceled") {
		return message
	}
	if strings.Contains(trimmed, "MCP server") || strings.Contains(trimmed, "mcp_startup") || strings.Contains(trimmed, "mcp__") {
		return ""
	}
	return message
}

// Snapshot computes the card state of one candidate. Every valid channel Turn
// gets a card immediately, before plan or tool activity, and its terminal
// answer patches that same card.
func (candidate ProgressCandidate) Snapshot(now time.Time) (ProgressSnapshot, bool) {
	card := ProgressCard{AssistantName: strings.TrimSpace(candidate.AssistantName), TurnStatus: candidate.TurnStatus, Answer: strings.TrimSpace(candidate.Answer), Permission: candidate.Permission, Question: candidate.Question, ActionContext: candidate.ActionContext}
	card.Items = planChecklist(candidate.PlanEvent)
	if !card.Terminal() {
		card.CurrentTool = currentToolTitle(candidate.ToolEvents)
	}
	if candidate.TurnStatus == "failed" || candidate.TurnStatus == "canceled" {
		card.FailureText = FailureReplyText(candidate.TurnStatus, candidate.FailureMessage)
	}
	end := now
	if candidate.CompletedAt != nil {
		end = *candidate.CompletedAt
	}
	if elapsed := end.Sub(candidate.StartedAt); elapsed > 0 {
		card.ElapsedSeconds = int(elapsed / time.Second)
	}
	snapshot := ProgressSnapshot{Locator: candidate.Locator, ConversationID: candidate.ConversationID, TurnID: candidate.TurnID, Card: card, Sequence: candidate.Sequence}
	if !snapshot.valid() {
		return ProgressSnapshot{}, false
	}
	return snapshot, true
}

// planChecklist decodes the newest plan frame. Entry order is the runtime's
// own order; unknown statuses are shown as pending rather than dropped.
func planChecklist(raw json.RawMessage) []ChecklistItem {
	if len(raw) == 0 {
		return nil
	}
	var frame acpFrame
	if json.Unmarshal(raw, &frame) != nil || frame.Kind != "plan" {
		return nil
	}
	items := make([]ChecklistItem, 0, len(frame.Data.Entries))
	for _, entry := range frame.Data.Entries {
		text := boundedProgressText(entry.Content)
		if text == "" {
			continue
		}
		status := entry.Status
		if status != ChecklistInProgress && status != ChecklistCompleted {
			status = ChecklistPending
		}
		items = append(items, ChecklistItem{Text: text, Status: status})
		if len(items) == progressItemLimit {
			break
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

// currentToolTitle returns the newest member-visible tool title. Frames are
// newest first; startup noise is skipped instead of ending the search, so a
// real tool call behind it is still shown.
func currentToolTitle(frames []json.RawMessage) string {
	for _, raw := range frames {
		var frame acpFrame
		if json.Unmarshal(raw, &frame) != nil || frame.Kind != "tool" {
			continue
		}
		if IsMCPStartupNoise(frame.ToolID, frame.Title) {
			continue
		}
		if title := boundedProgressText(frame.Title); title != "" {
			return title
		}
	}
	return ""
}

func boundedProgressText(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(value, "\r", " "), "\n", " "))
	if utf8.RuneCountInString(value) > progressTextLimit {
		runes := []rune(value)
		value = string(runes[:progressTextLimit]) + "…"
	}
	return value
}

// ProgressCandidateSource projects the Turns of this channel that may need a
// progress card.
type ProgressCandidateSource interface {
	ListProgressCandidates(ctx context.Context, limit int) ([]ProgressCandidate, error)
}

// PendingChatTurn is the durable channel route for a submitted Turn. The
// actual Turn, messages and events deliberately do not live here: personal
// Agent sessions are stored in the owner's development environment.
type PendingChatTurn struct {
	Locator           ThreadLocator
	ExternalMessageID string
	UserID            string
	WorkspaceID       string
	AgentBotID        string
	ConversationID    string
	TurnID            string
	CardMessageID     string
	CreatedAt         time.Time
}

// PendingChatTurnCursor is an exclusive stable cursor for fair polling.
// Callers reset it after an empty page to wrap around to the oldest row.
type PendingChatTurnCursor struct {
	CreatedAt         time.Time
	Provider          string
	TenantID          string
	ExternalMessageID string
}

// PendingChatTurnStore lists channel-owned submitted Turns without joining
// the Workspace Agent storage, which may be remote SQLite.
type PendingChatTurnStore interface {
	ListPendingChatTurns(context.Context, string, string, PendingChatTurnCursor, int) ([]PendingChatTurn, error)
}

// ProgressWriter upserts the single card row and outbox row of one Turn. It
// owns dedupe (same digest) and throttling (minimum interval), so two relay
// workers cannot patch the same card twice for one change.
type ProgressWriter interface {
	UpsertProgress(ctx context.Context, snapshot ProgressSnapshot, now time.Time, throttle time.Duration) (Outbox, bool, error)
}

type ProgressCardStore = imgateway.ProgressCardStore

// ProgressStore is the whole durable seam P2 adds on top of Repository.
type ProgressStore interface {
	ProgressCandidateSource
	ProgressWriter
	ProgressCardStore
	FlowCompletionSource
}

// ProgressRelay keeps one interactive card per Turn in step with the Turn's
// plan and tool activity. It never posts a second card: the store dedupes by
// digest and throttles by time, and the adapter patches the recorded message.
type ProgressRelay struct {
	source   ProgressCandidateSource
	writer   ProgressWriter
	throttle time.Duration
	now      func() time.Time
}

func NewProgressRelay(source ProgressCandidateSource, writer ProgressWriter) (*ProgressRelay, error) {
	if source == nil || writer == nil {
		return nil, ErrInvalid
	}
	return &ProgressRelay{source: source, writer: writer, throttle: progressThrottle, now: func() time.Time { return time.Now().UTC() }}, nil
}

// Relay upserts the card of one candidate. The bool reports whether a
// delivery was queued: an unchanged or throttled card queues nothing.
func (relay *ProgressRelay) Relay(ctx context.Context, candidate ProgressCandidate) (Outbox, bool, error) {
	if relay == nil {
		return Outbox{}, false, ErrInvalid
	}
	snapshot, ok := candidate.Snapshot(relay.now())
	if !ok {
		return Outbox{}, false, nil
	}
	return relay.writer.UpsertProgress(ctx, snapshot, relay.now(), relay.throttle)
}

func (relay *ProgressRelay) Run(ctx context.Context, interval time.Duration, limit int, onError func(error)) {
	if relay == nil || interval <= 0 || limit <= 0 {
		if onError != nil {
			onError(ErrInvalid)
		}
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		candidates, err := relay.source.ListProgressCandidates(ctx, limit)
		if err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		for _, candidate := range candidates {
			if _, _, err = relay.Relay(ctx, candidate); err != nil && ctx.Err() == nil && onError != nil {
				onError(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
