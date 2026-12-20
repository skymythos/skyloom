package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) coldSandboxDirectoryAvailable(ctx context.Context, principal identity.Principal) (bool, PersonalSandboxSnapshot) {
	if shouldUsePGAuthorityEnv() {
		return false, PersonalSandboxSnapshot{}
	}
	if a == nil || a.wakeStore == nil || a.sandboxCoordinator == nil || strings.TrimSpace(principal.SubjectID) == "" {
		return false, PersonalSandboxSnapshot{}
	}
	snapshot, err := a.sandboxCoordinator.PersonalSandboxState(ctx, principal)
	if err != nil || snapshot.RecoveryRequired {
		return false, snapshot
	}
	if !snapshot.Exists || snapshot.ColdOrWaking {
		return true, snapshot
	}
	return false, snapshot
}

func mergeArchivedDirectoryItems(items, cached []Conversation) []Conversation {
	seen := make(map[string]struct{}, len(items))
	merged := make([]Conversation, 0, len(items)+len(cached))
	for _, item := range items {
		seen[item.ID] = struct{}{}
		merged = append(merged, item)
	}
	for _, prev := range cached {
		if _, exists := seen[prev.ID]; !exists && prev.Archived {
			merged = append(merged, prev)
		}
	}
	return merged
}

func (a *Application) saveActiveDirectoryCacheBestEffort(ctx context.Context, userID, workspaceID string, items []Conversation) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" {
		return
	}
	cached, ok, err := a.wakeStore.LoadCachedConversations(ctx, userID, workspaceID)
	merged := items
	if err == nil && ok {
		merged = mergeArchivedDirectoryItems(items, cached)
	}
	logWakeCacheErr(ctx, "save_cached_conversations", a.wakeStore.SaveCachedConversations(ctx, userID, workspaceID, merged, time.Now().UTC()))
}

func (a *Application) refreshDirectoryCacheBestEffort(ctx context.Context, principal identity.Principal, workspaceID string) {
	if a == nil || a.wakeStore == nil || a.turns == nil {
		return
	}
	items, err := a.turns.ListPersonalConversations(ctx, principal.SubjectID, workspaceID, ConversationTypeAgentSession)
	if err == nil {
		a.saveActiveDirectoryCacheBestEffort(ctx, principal.SubjectID, workspaceID, items)
	}
}

func (a *Application) listPersonalConversationsWithFallback(ctx context.Context, principal identity.Principal, workspaceID string, kind ConversationType) ([]Conversation, error) {
	items, err := a.turns.ListPersonalConversations(ctx, principal.SubjectID, workspaceID, kind)
	if err == nil {
		if a.wakeStore != nil && (kind == "" || kind == ConversationTypeAgentSession) {
			a.saveActiveDirectoryCacheBestEffort(ctx, principal.SubjectID, workspaceID, items)
			items = mergeDirectoryConversations(items, listPendingConversationsLogged(ctx, a.wakeStore.ListPendingNewConversations, principal.SubjectID, workspaceID))
		}
		return items, nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) || (kind != "" && kind != ConversationTypeAgentSession) {
		return nil, err
	}
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		return nil, err
	}
	return a.coldDirectoryConversations(ctx, principal, workspaceID, kind, snapshot)
}

func (a *Application) coldDirectoryConversations(ctx context.Context, principal identity.Principal, workspaceID string, kind ConversationType, snapshot PersonalSandboxSnapshot) ([]Conversation, error) {
	var merged []Conversation
	if snapshot.Exists {
		cached, _, err := a.wakeStore.LoadCachedConversations(ctx, principal.SubjectID, workspaceID)
		if err != nil {
			return nil, err
		}
		for _, item := range cached {
			if !item.Archived {
				merged = append(merged, item)
			}
		}
	}
	pending, err := a.wakeStore.ListPendingNewConversations(ctx, principal.SubjectID, workspaceID)
	if err != nil {
		return nil, err
	}
	merged = mergeDirectoryConversations(merged, pending)
	if kind == "" {
		hosted, hostedErr := a.turns.ListConversations(ctx, principal.SubjectID, workspaceID, ConversationTypeAssistantChat)
		if hostedErr == nil {
			merged = mergeDirectoryConversations(merged, hosted)
		}
	}
	sortConversationDirectory(merged)
	return merged, nil
}

func (a *Application) listPersonalConversationsPageWithFallback(ctx context.Context, principal identity.Principal, workspaceID string, kind ConversationType, page, size int) (ConversationPage, error) {
	result, err := a.turns.ListPersonalConversationsPage(ctx, principal.SubjectID, workspaceID, kind, page, size)
	if err == nil {
		return a.mergeOnlinePendingPage(ctx, principal.SubjectID, workspaceID, kind, page, size, result), nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) || (kind != "" && kind != ConversationTypeAgentSession) {
		return ConversationPage{}, err
	}
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		return ConversationPage{}, err
	}
	query, qErr := conversationListQuery(page, size)
	if qErr != nil {
		return ConversationPage{}, qErr
	}
	items, coldErr := a.coldDirectoryConversations(ctx, principal, workspaceID, kind, snapshot)
	if coldErr != nil {
		return ConversationPage{}, coldErr
	}
	return sliceConversationPage(items, query), nil
}

func (a *Application) mergeOnlinePendingPage(ctx context.Context, userID, workspaceID string, kind ConversationType, page, size int, result ConversationPage) ConversationPage {
	if a.wakeStore == nil || (kind != "" && kind != ConversationTypeAgentSession) {
		return result
	}
	if len(result.Items) > 0 {
		logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, userID, workspaceID, result.Items, time.Now().UTC()))
	}
	if page != 1 {
		return result
	}
	pending := listPendingConversationsLogged(ctx, a.wakeStore.ListPendingNewConversations, userID, workspaceID)
	if len(pending) == 0 {
		return result
	}
	query, err := conversationListQuery(1, size)
	if err != nil {
		return result
	}
	before := len(result.Items)
	merged := mergeDirectoryConversations(result.Items, pending)
	sortConversationDirectory(merged)
	sliced := sliceConversationPage(merged, query)
	sliced.Total = result.Total + max(0, len(merged)-before)
	return sliced
}

func mergeDirectoryConversations(base, additions []Conversation) []Conversation {
	idx := make(map[string]int, len(base))
	out := make([]Conversation, 0, len(base)+len(additions))
	for _, item := range base {
		idx[item.ID] = len(out)
		out = append(out, item)
	}
	for _, item := range additions {
		if pos, exists := idx[item.ID]; exists {
			if isDefaultConversationTitle(out[pos].Title) && !isDefaultConversationTitle(item.Title) {
				out[pos].Title = item.Title
			}
			if item.UpdatedAt.After(out[pos].UpdatedAt) {
				out[pos].UpdatedAt = item.UpdatedAt
			}
			continue
		}
		idx[item.ID], out = len(out), append(out, item)
	}
	return out
}

func (a *Application) projectListWithColdFallback(ctx context.Context, principal identity.Principal, workspaceID string, callLive func() (json.RawMessage, error)) (json.RawMessage, error) {
	result, err := callLive()
	if err == nil {
		if a.wakeStore != nil {
			now := time.Now().UTC()
			logWakeCacheErr(ctx, "save_cached_projects", a.wakeStore.SaveCachedProjects(ctx, principal.SubjectID, workspaceID, result, now))
			if convs := conversationsFromProjectsJSON(principal.SubjectID, workspaceID, result); len(convs) > 0 {
				logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, principal.SubjectID, workspaceID, convs, now))
			}
		}
		return result, nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) {
		return nil, err
	}
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		return nil, err
	}
	if !snapshot.Exists {
		return json.RawMessage(`[]`), nil
	}
	cached, ok, cacheErr := a.wakeStore.LoadCachedProjects(ctx, principal.SubjectID, workspaceID)
	if cacheErr != nil {
		return nil, cacheErr
	}
	if !ok {
		return json.RawMessage(`[]`), nil
	}
	return cached, nil
}

func (a *Application) projectThreadListWithColdFallback(ctx context.Context, principal identity.Principal, workspaceID, projectID string, callLive func() (json.RawMessage, error)) (json.RawMessage, error) {
	result, err := callLive()
	if err == nil {
		a.cacheProjectThreadsBestEffort(ctx, principal.SubjectID, workspaceID, projectID, result)
		return result, nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) {
		return nil, err
	}
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		return nil, err
	}
	if !snapshot.Exists {
		return json.RawMessage(`[]`), nil
	}
	cached, ok, cacheErr := a.wakeStore.LoadCachedProjectThreads(ctx, principal.SubjectID, workspaceID, projectID)
	if cacheErr != nil {
		return nil, cacheErr
	}
	if !ok {
		return json.RawMessage(`[]`), nil
	}
	return cached, nil
}

func (a *Application) cacheProjectThreadsBestEffort(ctx context.Context, userID, workspaceID, projectID string, raw json.RawMessage) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || projectID == "" {
		return
	}
	now := time.Now().UTC()
	logWakeCacheErr(ctx, "save_cached_project_threads", a.wakeStore.SaveCachedProjectThreads(ctx, userID, workspaceID, projectID, raw, now))
	if convs := conversationsFromThreadsJSON(userID, workspaceID, projectID, raw); len(convs) > 0 {
		logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, userID, workspaceID, convs, now))
	}
}

func (a *Application) upsertConversationDirectoryBestEffort(ctx context.Context, userID, workspaceID string, items []Conversation) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || len(items) == 0 {
		return
	}
	logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, userID, workspaceID, items, time.Now().UTC()))
}

func (a *Application) removeConversationDirectoryBestEffort(ctx context.Context, userID, workspaceID string, ids ...string) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || len(ids) == 0 {
		return
	}
	logWakeCacheErr(ctx, "remove_cached_conversations", a.wakeStore.RemoveCachedConversations(ctx, userID, workspaceID, ids, time.Now().UTC()))
}

func (a *Application) removeProjectDirectoryBestEffort(ctx context.Context, userID, workspaceID, projectID string, convIDs []string) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" {
		return
	}
	now := time.Now().UTC()
	if projectID != "" {
		logWakeCacheErr(ctx, "remove_cached_project", a.wakeStore.RemoveCachedProject(ctx, userID, workspaceID, projectID, now))
		logWakeCacheErr(ctx, "remove_cached_project_threads", a.wakeStore.RemoveCachedProjectThreads(ctx, userID, workspaceID, projectID, now))
	}
	if len(convIDs) > 0 {
		logWakeCacheErr(ctx, "remove_cached_conversations", a.wakeStore.RemoveCachedConversations(ctx, userID, workspaceID, convIDs, now))
	}
}

func (a *Application) upsertProjectDirectoryBestEffort(ctx context.Context, userID, workspaceID string, raw json.RawMessage) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || len(raw) == 0 {
		return
	}
	now := time.Now().UTC()
	logWakeCacheErr(ctx, "upsert_cached_project", a.wakeStore.UpsertCachedProject(ctx, userID, workspaceID, raw, now))
	if convs := conversationsFromProjectsJSON(userID, workspaceID, json.RawMessage("["+string(raw)+"]")); len(convs) > 0 {
		logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, userID, workspaceID, convs, now))
	}
}

func (a *Application) upsertProjectThreadDirectoryBestEffort(ctx context.Context, userID, workspaceID, projectID string, raw json.RawMessage) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || projectID == "" || len(raw) == 0 {
		return
	}
	now := time.Now().UTC()
	logWakeCacheErr(ctx, "upsert_cached_project_thread", a.wakeStore.UpsertCachedProjectThread(ctx, userID, workspaceID, projectID, raw, now))
	if convs := conversationsFromThreadsJSON(userID, workspaceID, projectID, json.RawMessage("["+string(raw)+"]")); len(convs) > 0 {
		logWakeCacheErr(ctx, "upsert_cached_conversations", a.wakeStore.UpsertCachedConversations(ctx, userID, workspaceID, convs, now))
	}
}

func (a *Application) getConversationWithFallback(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, allowOverlay bool, load func() (ConversationDetail, error)) (ConversationDetail, error) {
	if a == nil || a.wakeStore == nil {
		return load()
	}
	intakes, intakeErr := a.wakeStore.ListConversationIntakes(ctx, principal.SubjectID, workspaceID, conversationID)
	detail, err := load()
	if err == nil {
		if !allowOverlay {
			return detail, nil
		}
		return overlayLoadedConversation(detail, intakes, intakeErr), nil
	}
	if allowOverlay && canSynthesizePendingDetail(err, intakes, intakeErr) {
		detail := buildWakeConversationDetail(intakes)
		detail.Conversation = applyPendingIntakeTitle(a.enrichColdWakeConversation(ctx, principal.SubjectID, workspaceID, detail.Conversation), intakes)
		return detail, nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) {
		return ConversationDetail{}, err
	}
	return a.resolveColdConversationUnavailable(ctx, principal, workspaceID, conversationID, intakes, allowOverlay, err)
}

func overlayLoadedConversation(detail ConversationDetail, intakes []wakeIntakeRecord, intakeErr error) ConversationDetail {
	if intakeErr != nil || len(intakes) == 0 {
		return detail
	}
	return overlayWakeIntakes(detail, intakes)
}

func canSynthesizePendingDetail(err error, intakes []wakeIntakeRecord, intakeErr error) bool {
	if intakeErr != nil || len(intakes) == 0 || !hasNonHandedOffIntake(intakes) {
		return false
	}
	return errors.Is(err, ErrAgentServerUnavailable) || errors.Is(err, ErrNotFound)
}

func (a *Application) resolveColdConversationUnavailable(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, intakes []wakeIntakeRecord, allowOverlay bool, originErr error) (ConversationDetail, error) {
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		if snapshot.RecoveryRequired {
			return ConversationDetail{}, ErrSandboxRecoveryRequired
		}
		return ConversationDetail{}, originErr
	}
	if allowOverlay && hasNonHandedOffIntake(intakes) {
		detail := buildWakeConversationDetail(intakes)
		detail.Conversation = applyPendingIntakeTitle(a.enrichColdWakeConversation(ctx, principal.SubjectID, workspaceID, detail.Conversation), intakes)
		return detail, nil
	}
	_, found, cacheInit, cacheErr := a.wakeStore.HasCachedOrIntakeConversation(ctx, principal.SubjectID, workspaceID, conversationID)
	if cacheErr != nil {
		return ConversationDetail{}, cacheErr
	}
	if !found && cacheInit {
		return ConversationDetail{}, ErrNotFound
	}
	if snapshot.Waking {
		return ConversationDetail{}, ErrSandboxWaking
	}
	return ConversationDetail{}, originErr
}

func hasNonHandedOffIntake(intakes []wakeIntakeRecord) bool {
	for _, item := range intakes {
		if item.Status != wakeIntakeHandedOff {
			return true
		}
	}
	return false
}

func overlayWakeIntakes(detail ConversationDetail, intakes []wakeIntakeRecord) ConversationDetail {
	existingTurns := make(map[string]Turn, len(detail.Turns))
	for _, t := range detail.Turns {
		existingTurns[t.ID] = t
	}
	existingMessages := make(map[string]struct{}, len(detail.Messages))
	for _, m := range detail.Messages {
		existingMessages[m.ID] = struct{}{}
	}
	for i, item := range intakes {
		if _, exists := existingTurns[item.TurnID]; exists {
			continue
		}
		if shouldSkipWakeIntakeOverlay(detail, item, intakes[i+1:]) {
			continue
		}
		appendOverlayIntake(&detail, item, existingTurns, existingMessages)
	}
	return detail
}

func shouldSkipWakeIntakeOverlay(detail ConversationDetail, item wakeIntakeRecord, laterIntakes []wakeIntakeRecord) bool {
	if item.Status == wakeIntakeHandedOff || hasRetryingIntake(item.TurnID, laterIntakes) {
		return true
	}
	if item.Status != wakeIntakeFailed && item.Status != wakeIntakeCanceled {
		return false
	}
	if item.Request.RetryTurnID != "" && item.FailureCode == "chat.conflict" {
		return true
	}
	return hasLaterRealActivity(detail, item.CreatedAt)
}

func hasRetryingIntake(turnID string, laterIntakes []wakeIntakeRecord) bool {
	for _, next := range laterIntakes {
		if next.Status != wakeIntakeHandedOff && next.Request.RetryTurnID == turnID {
			return true
		}
	}
	return false
}

func appendOverlayIntake(detail *ConversationDetail, item wakeIntakeRecord, existingTurns map[string]Turn, existingMessages map[string]struct{}) {
	msg, turn, evs := intakeProjection(item)
	if item.Request.RetryTurnID != "" {
		if src, ok := existingTurns[item.Request.RetryTurnID]; ok && src.MessageID != "" {
			turn.MessageID = src.MessageID
		}
	} else if _, msgExists := existingMessages[msg.ID]; !msgExists {
		overlayWakeAcceptedOrdinal(detail, &msg, turn, evs)
		existingMessages[msg.ID] = struct{}{}
		detail.Messages = append(detail.Messages, msg)
		appendPageMessageID(detail, msg.ID)
	}
	existingTurns[turn.ID] = turn
	detail.Turns = append(detail.Turns, turn)
	detail.Events = append(detail.Events, evs...)
}

func overlayWakeAcceptedOrdinal(detail *ConversationDetail, msg *Message, turn Turn, evs []Event) {
	nextOrd := nextWakeOverlayOrdinal(detail)
	if nextOrd <= 0 {
		return
	}
	msg.Ordinal = nextOrd
	for i := range evs {
		if evs[i].Type == EventTurnAccepted {
			evs[i].Data = enrichTurnEventData(evs[i].Data, turn, msg, "queued")
		}
	}
}

func nextWakeOverlayOrdinal(detail *ConversationDetail) int64 {
	var maxOrd int64
	for _, m := range detail.Messages {
		maxOrd = max(maxOrd, m.Ordinal)
	}
	if maxOrd > 0 {
		return maxOrd + 2
	}
	if detail.History != nil {
		return 2
	}
	return 0
}

func appendPageMessageID(detail *ConversationDetail, id string) {
	if detail.History != nil && !slices.Contains(detail.History.PageMessageIDs, id) {
		detail.History.PageMessageIDs = append(detail.History.PageMessageIDs, id)
	}
}

func (a *Application) enrichColdWakeConversation(ctx context.Context, userID, workspaceID string, base Conversation) Conversation {
	cached, ok := a.findCachedConversation(ctx, userID, workspaceID, base.ID)
	if !ok {
		return base
	}
	return mergeColdWakeConversationMetadata(base, cached)
}

func (a *Application) findCachedConversation(ctx context.Context, userID, workspaceID, conversationID string) (Conversation, bool) {
	if a == nil || a.wakeStore == nil || userID == "" || workspaceID == "" || conversationID == "" {
		return Conversation{}, false
	}
	items, ok, err := a.wakeStore.LoadCachedConversations(ctx, userID, workspaceID)
	if err != nil || !ok {
		return Conversation{}, false
	}
	for _, item := range items {
		if item.ID == conversationID {
			return item, true
		}
	}
	return Conversation{}, false
}

func mergeColdWakeConversationMetadata(base, cached Conversation) Conversation {
	if isDefaultConversationTitle(base.Title) && !isDefaultConversationTitle(cached.Title) {
		base.Title = cached.Title
	}
	base.Title = firstNonEmpty(base.Title, cached.Title)
	base.RuntimeID, base.ProjectID, base.ProjectRole = firstNonEmpty(base.RuntimeID, cached.RuntimeID), firstNonEmpty(base.ProjectID, cached.ProjectID), firstNonEmpty(base.ProjectRole, cached.ProjectRole)
	base.ThreadID, base.ParentConversationID = firstNonEmpty(base.ThreadID, cached.ThreadID), firstNonEmpty(base.ParentConversationID, cached.ParentConversationID)
	if base.ActionMode == "" {
		base.ActionMode = cached.ActionMode
		base.ActionModeRevision = cached.ActionModeRevision
	}
	if base.AgentBotID == "" {
		base.AgentBotID = cached.AgentBotID
		base.AgentBotRevision = cached.AgentBotRevision
	}
	if !cached.CreatedAt.IsZero() && (base.CreatedAt.IsZero() || cached.CreatedAt.Before(base.CreatedAt)) {
		base.CreatedAt = cached.CreatedAt
	}
	if cached.UpdatedAt.After(base.UpdatedAt) {
		base.UpdatedAt = cached.UpdatedAt
	}
	return base
}

func baseWakeConversation(intakes []wakeIntakeRecord) Conversation {
	for _, item := range intakes {
		if item.Status != wakeIntakeHandedOff {
			return item.Acceptance.Conversation
		}
	}
	return intakes[0].Acceptance.Conversation
}

func applyPendingIntakeTitle(conv Conversation, intakes []wakeIntakeRecord) Conversation {
	if !isDefaultConversationTitle(conv.Title) {
		return conv
	}
	for _, item := range intakes {
		if item.Status != wakeIntakeHandedOff && strings.TrimSpace(item.Request.Text) != "" {
			conv.Title = title(item.Request.Text)
			break
		}
	}
	return conv
}

func withAnchoredWakeDelivery(msg Message, status wakeIntakeStatus, anchored *bool) Message {
	if *anchored || (status != wakeIntakePending && status != wakeIntakeHandingOff) {
		return msg
	}
	*anchored = true
	if msg.DeliveredAt == nil {
		t := msg.CreatedAt
		msg.DeliveredAt = &t
	}
	return msg
}

func buildWakeConversationDetail(intakes []wakeIntakeRecord) ConversationDetail {
	detail := ConversationDetail{Queue: agentconversationv1.QueueState{}, Conversation: baseWakeConversation(intakes), Messages: make([]Message, 0, len(intakes)), Turns: make([]Turn, 0, len(intakes)), Events: make([]Event, 0, len(intakes)), Proposals: []ActionProposal{}}
	firstActiveAnchored := false
	for i, item := range intakes {
		if item.Status == wakeIntakeHandedOff || hasRetryingIntake(item.TurnID, intakes[i+1:]) {
			continue
		}
		msg, turn, evs := intakeProjection(item)
		msg = withAnchoredWakeDelivery(msg, item.Status, &firstActiveAnchored)
		detail.Messages = append(detail.Messages, msg)
		detail.Turns = append(detail.Turns, turn)
		detail.Events = append(detail.Events, evs...)
		if item.UpdatedAt.After(detail.Conversation.UpdatedAt) {
			detail.Conversation.UpdatedAt = item.UpdatedAt
		}
	}
	return detail
}

func intakeProjection(item wakeIntakeRecord) (Message, Turn, []Event) {
	msg := item.Acceptance.Message
	turn := item.Acceptance.Turn
	turn.Revision = item.Revision
	turn.UpdatedAt = item.UpdatedAt
	events := append([]Event(nil), item.Acceptance.Events...)
	for i := range events {
		if events[i].Cursor == 0 {
			events[i].Cursor = uint64(i + 1)
		}
	}
	switch item.Status {
	case wakeIntakeFailed:
		turn.Status, turn.FailureCode, turn.FailureMessage, turn.CompletedAt = TurnFailed, item.FailureCode, item.FailureMessage, &item.UpdatedAt
		if payload, err := json.Marshal(wakeTurnStatusPayload{Status: "failed", Message: item.FailureMessage}); err == nil {
			events = append(events, Event{Cursor: item.Revision, TurnID: turn.ID, Sequence: turn.NextEventSequence + 1, Type: EventTurnFailed, Data: payload, OccurredAt: item.UpdatedAt})
		}
	case wakeIntakeCanceled:
		turn.Status, turn.CompletedAt = TurnCanceled, &item.UpdatedAt
		if payload, err := json.Marshal(wakeTurnStatusPayload{Status: "canceled"}); err == nil {
			events = append(events, Event{Cursor: item.Revision, TurnID: turn.ID, Sequence: turn.NextEventSequence + 1, Type: EventTurnCanceled, Data: payload, OccurredAt: item.UpdatedAt})
		}
	}
	return msg, turn, events
}
