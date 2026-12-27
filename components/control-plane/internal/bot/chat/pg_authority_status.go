package workspaceagent

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	TurnYielded      TurnStatus = "yielded"
	EventTurnYielded EventType  = "turn.yielded"
)

func (r *LocalConversationRepository) listPGConversations(ctx context.Context, user, ws string) ([]Conversation, error) {
	records, err := r.pgAuthority.ListConversations(ctx, user, ws)
	if err != nil {
		return nil, mapPGAuthorityErr(err)
	}
	statuses, err := r.pgAuthority.ListConversationStatuses(ctx, user, ws)
	if err != nil {
		return nil, mapPGAuthorityErr(err)
	}
	out := make([]Conversation, 0, len(records))
	for _, rec := range records {
		if rec.Deleted {
			continue
		}
		conv := decodePGConversation(rec)
		applyPGConversationStatus(&conv, statuses[conv.ID])
		out = append(out, conv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (r *LocalConversationRepository) pgConversationPage(ctx context.Context, owner, ws string, query api.ConversationListQuery) (ConversationPage, error) {
	records, err := r.pgAuthority.ListConversations(ctx, owner, ws)
	if err != nil {
		return ConversationPage{}, mapPGAuthorityErr(err)
	}
	statuses, err := r.pgAuthority.ListConversationStatuses(ctx, owner, ws)
	if err != nil {
		return ConversationPage{}, mapPGAuthorityErr(err)
	}
	var excluded map[string]struct{}
	if len(query.ExcludedIDs) > 0 {
		excluded = make(map[string]struct{}, len(query.ExcludedIDs))
		for _, id := range query.ExcludedIDs {
			excluded[id] = struct{}{}
		}
	}
	items := make([]Conversation, 0, len(records))
	for _, rec := range records {
		if rec.Deleted {
			continue
		}
		if _, skip := excluded[rec.ID]; skip {
			continue
		}
		conv := decodePGConversation(rec)
		applyPGConversationStatus(&conv, statuses[conv.ID])
		items = append(items, conv)
	}
	sortConversationDirectory(items)
	return sliceConversationPage(items, query), nil
}

type pgDetailTurnStats struct {
	activeCount     int
	runningCount    int
	queuedCount     int
	waitingInput    bool
	waitingApproval bool
	latestTurn      *Turn
}

func classifyPGTurnForDetail(raw conversationpg.Turn, decoded Turn, stats *pgDetailTurnStats) {
	rawStatus := strings.ToLower(strings.TrimSpace(raw.Status))
	if conversationpg.IsActiveStatus(rawStatus) || conversationpg.IsActiveStatus(string(decoded.Status)) {
		stats.activeCount++
	}
	switch rawStatus {
	case "waiting", "waiting_question":
		stats.waitingInput = true
	case "waiting_permission":
		stats.waitingApproval = true
	case "running":
		stats.runningCount++
	case "queued":
		stats.queuedCount++
	default:
		switch decoded.Status {
		case TurnRunning:
			stats.runningCount++
		case TurnQueued:
			stats.queuedCount++
		default:
			// Completed or canceled turns do not contribute to active turn counts.
		}
	}
	updateLatestPGTurn(stats, decoded)
}

func updateLatestPGTurn(stats *pgDetailTurnStats, decoded Turn) {
	if stats.latestTurn == nil || decoded.UpdatedAt.After(stats.latestTurn.UpdatedAt) || (decoded.UpdatedAt.Equal(stats.latestTurn.UpdatedAt) && decoded.ID > stats.latestTurn.ID) {
		copyTurn := decoded
		stats.latestTurn = &copyTurn
	}
}

func applyPGConversationDetailStatus(conv *Conversation, stats pgDetailTurnStats, proposals []ActionProposal) {
	if conv == nil {
		return
	}
	waitingApproval := stats.waitingApproval
	for _, p := range proposals {
		if p.Status == ProposalPending {
			waitingApproval = true
			break
		}
	}
	lastTurnStatus := ""
	if stats.latestTurn != nil {
		lastTurnStatus = string(stats.latestTurn.Status)
	}
	conv.RunningTurnCount = stats.activeCount
	conv.LastTurnStatus = lastTurnStatus
	conv.ExecutionState = deriveConversationExecutionState(
		stats.runningCount,
		stats.queuedCount,
		stats.waitingInput,
		waitingApproval,
		lastTurnStatus,
	)
}

func applyPGConversationStatus(conv *Conversation, summary conversationpg.ConversationStatusSummary) {
	if conv == nil {
		return
	}
	lastStatus := normalizePGListTurnStatus(summary.LastTurnStatus)
	conv.RunningTurnCount = summary.ActiveTurnCount
	conv.LastTurnStatus = lastStatus
	conv.ExecutionState = deriveConversationExecutionState(
		summary.RunningTurnCount,
		summary.QueuedTurnCount,
		summary.WaitingInputCount > 0,
		summary.WaitingApprovalCount > 0 || summary.PendingProposalCount > 0,
		lastStatus,
	)
}

func normalizePGListTurnStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "":
		return ""
	case "completed", "succeeded":
		return string(TurnSucceeded)
	case "failed", "error":
		return string(TurnFailed)
	case "canceled", "cancelled":
		return string(TurnCanceled)
	case "cancel_requested":
		return "cancel_requested"
	case "yielded":
		return string(TurnYielded)
	case "running":
		return string(TurnRunning)
	case "queued":
		return string(TurnQueued)
	default:
		return strings.ToLower(strings.TrimSpace(status))
	}
}

func deriveConversationExecutionState(runningCount, queuedCount int, waitingInput, awaitingApproval bool, lastTurnStatus string) string {
	switch {
	case waitingInput:
		return "waiting_input"
	case awaitingApproval:
		return "awaiting_approval"
	case runningCount > 0:
		return "running"
	case queuedCount > 0:
		return "queued"
	case lastTurnStatus == string(TurnFailed):
		return "failed"
	case lastTurnStatus == string(TurnCanceled) || lastTurnStatus == "cancelled" || lastTurnStatus == "cancel_requested":
		return "canceled"
	default:
		return ""
	}
}

func fillPGConversationDefaults(conv *Conversation, rec conversationpg.Conversation) {
	if conv.ID == "" {
		conv.ID = rec.ID
	}
	if conv.UserID == "" {
		conv.UserID = rec.UserID
	}
	if conv.WorkspaceID == "" {
		conv.WorkspaceID = rec.WorkspaceID
	}
	if conv.Type == "" {
		conv.Type = ConversationTypeAgentSession
	}
	if conv.ActionMode == "" {
		conv.ActionMode = ActionModeAutomatic
	}
	if conv.ActionModeRevision == 0 {
		conv.ActionModeRevision = 1
	}
	if conv.UpdatedAt.IsZero() {
		conv.UpdatedAt = rec.UpdatedAt
	}
	if conv.CreatedAt.IsZero() {
		conv.CreatedAt = conv.UpdatedAt
	}
	conv.RunningTurnCount = 0
	conv.LastTurnStatus = ""
	conv.ExecutionState = ""
}

func (r *LocalConversationRepository) syncPGTurnPermissionStatus(ctx context.Context, user, convID, turnID string, ev Event) {
	if !shouldSyncPermissionEvent(r, turnID, ev) {
		return
	}
	expectedStatus, nextStatus, ok := permissionStatusTransition(ev.Data)
	if !ok {
		return
	}
	turns, err := r.pgAuthority.ListTurns(ctx, user, convID)
	if err != nil {
		return
	}
	for _, rec := range turns {
		if rec.ID != turnID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(rec.Status)) == expectedStatus {
			rec.Status = nextStatus
			rec.UpdatedAt = permissionEventTime(ev.OccurredAt, rec.UpdatedAt)
			if upsertErr := r.pgAuthority.UpsertTurn(ctx, rec); upsertErr != nil {
				slog.Debug("sync pg turn permission status failed", "turnId", turnID, "error", upsertErr)
			}
		}
		return
	}
}

func shouldSyncPermissionEvent(r *LocalConversationRepository, turnID string, ev Event) bool {
	return r != nil && r.pgAuthority != nil && ev.Type == EventAgentACP && strings.TrimSpace(turnID) != ""
}

func permissionEventTime(occurredAt, fallback time.Time) time.Time {
	if occurredAt.IsZero() {
		return fallback
	}
	return occurredAt.UTC()
}

func permissionStatusTransition(data json.RawMessage) (string, string, bool) {
	var payload agentbotv1.Event
	if json.Unmarshal(data, &payload) != nil {
		return "", "", false
	}
	switch payload.Kind {
	case "permission":
		return "running", "waiting_permission", true
	case "permission_resolved":
		return "waiting_permission", "running", true
	default:
		return "", "", false
	}
}
