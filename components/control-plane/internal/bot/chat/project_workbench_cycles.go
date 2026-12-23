package workspaceagent

import (
	"context"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// workbenchCycleEvent 的 operation ID 和版本来自 PG 派发源日志，不从公开 eventId 猜测。
type workbenchCycleEvent struct {
	OperationID string
	Revision    uint64
	Source      api.ProjectSourceEvent
}

// mergeWorkbenchDispatchCycles 补齐 Runner 接受 Turn 以前的排队与依赖等待；
// Runner 的 queued 从 Turn.accepted 开始，两段时间互不重叠。
func (a *Application) mergeWorkbenchDispatchCycles(ctx context.Context, target workbenchTarget, analytics *api.ProjectAnalytics) error {
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return ErrCapabilityUnavailable
	}
	events, records, err := a.workbenchDispatchCycleFacts(ctx, target, repo)
	if err != nil {
		return err
	}
	observed := analytics.ObservedAt
	if observed.IsZero() {
		observed = time.Now().UTC()
	}
	history := newWorkbenchCycleHistory(records)
	for index := range events {
		history.accumulate(&analytics.Cycle, events, index, analytics.From, analytics.To, observed)
	}
	markMissingWorkbenchCycleHistory(&analytics.Cycle, records, history.first, target, analytics.From, analytics.To)
	history.markLegacyIntervals(&analytics.Cycle)
	finishWorkbenchCycle(&analytics.Cycle)
	return nil
}

type workbenchCycleHistory struct {
	first          map[string]uint64
	acceptedAt     map[string]time.Time
	legacyAccepted map[string]bool
	legacyBlocked  map[string]bool
}

func newWorkbenchCycleHistory(records []dispatchRecord) *workbenchCycleHistory {
	history := &workbenchCycleHistory{first: map[string]uint64{}, acceptedAt: map[string]time.Time{}, legacyAccepted: map[string]bool{}, legacyBlocked: map[string]bool{}}
	for _, record := range records {
		if !record.AcceptedAt.IsZero() {
			history.acceptedAt[record.Operation.ID] = record.AcceptedAt
		} else if record.Operation.TurnID != "" {
			history.legacyAccepted[record.Operation.ID] = true
		}
	}
	return history
}
func (h *workbenchCycleHistory) accumulate(cycle *api.ProjectCycleMetrics, events []workbenchCycleEvent, index int, from, to *time.Time, observed time.Time) {
	event := events[index]
	if h.first[event.OperationID] == 0 {
		h.first[event.OperationID] = event.Revision
	}
	kind := dispatchCycleKind(event.Source.Type)
	if h.legacyAccepted[event.OperationID] && kind != "" {
		h.legacyBlocked[event.OperationID] = h.legacyBlocked[event.OperationID] || kind == "blocked"
		return // 缺失 Runner 受理时间，不累计可能重叠的区间。
	}
	var end *time.Time
	if index+1 < len(events) && events[index+1].OperationID == event.OperationID {
		end = &events[index+1].Source.OccurredAt
	}
	end, valid := clipWorkbenchAcceptance(event.Source.OccurredAt, end, h.acceptedAt[event.OperationID])
	if valid {
		addWorkbenchCycleEvent(cycle, event.Source, end, from, to, observed)
	}
}
func clipWorkbenchAcceptance(start time.Time, end *time.Time, accepted time.Time) (*time.Time, bool) {
	if accepted.IsZero() {
		return end, true
	}
	if !start.Before(accepted) {
		return end, false
	}
	if end == nil || end.After(accepted) {
		return &accepted, true
	}
	return end, true
}
func (h *workbenchCycleHistory) markLegacyIntervals(cycle *api.ProjectCycleMetrics) {
	for id, missing := range h.legacyAccepted {
		if !missing || h.first[id] != 1 {
			continue
		}
		cycle.Queued.UnknownIntervals++
		if h.legacyBlocked[id] {
			cycle.Blocked.UnknownIntervals++
		}
	}
}

func addWorkbenchCycleEvent(cycle *api.ProjectCycleMetrics, source api.ProjectSourceEvent, end, from, to *time.Time, observed time.Time) {
	var total *api.DurationTotal
	switch dispatchCycleKind(source.Type) {
	case "queued":
		total = &cycle.Queued
	case "blocked":
		total = &cycle.Blocked
	default:
		return
	}
	addWorkbenchDuration(total, &source.OccurredAt, end, from, to, observed)
}

func dispatchCycleKind(kind string) string {
	switch strings.TrimPrefix(kind, "dispatch.") {
	case "pending_capacity", "preparing_thread", "thread_ready", "submitting", "admission_unknown":
		return "queued"
	case "blocked":
		return "blocked"
	default:
		return ""
	}
}

func addWorkbenchDuration(total *api.DurationTotal, start, end, from, to *time.Time, observed time.Time) {
	if !knownWorkbenchDuration(start, end) {
		total.UnknownIntervals++
		return
	}
	left, inside := workbenchDurationStart(*start, end, from, to)
	if !inside {
		return
	}
	if end == nil && (to == nil || to.After(observed)) {
		if !observed.Before(left) {
			total.OpenSince = append(total.OpenSince, left)
		}
		return
	}
	right := workbenchDurationEnd(end, to, observed)
	if right.Before(left) {
		total.UnknownIntervals++
		return
	}
	total.Milliseconds += right.Sub(left).Milliseconds()
}
func knownWorkbenchDuration(start, end *time.Time) bool {
	return start != nil && !start.IsZero() && (end == nil || !end.IsZero())
}
func workbenchDurationStart(left time.Time, end, from, to *time.Time) (time.Time, bool) {
	if from != nil && end != nil && !end.After(*from) {
		return left, false
	}
	if from != nil && left.Before(*from) {
		left = *from
	}
	return left, to == nil || left.Before(*to)
}
func workbenchDurationEnd(end, to *time.Time, observed time.Time) time.Time {
	right := observed
	if end != nil {
		right = *end
	}
	if to != nil && right.After(*to) {
		right = *to
	}
	return right
}
func markMissingWorkbenchCycleHistory(cycle *api.ProjectCycleMetrics, records []dispatchRecord, first map[string]uint64, target workbenchTarget, from, to *time.Time) {
	for _, record := range records {
		o := record.Operation
		if !workbenchCycleRecordInWindow(o, target, from, to) {
			continue
		}
		if first[o.ID] == 0 || first[o.ID] > 1 {
			cycle.Queued.UnknownIntervals++
			if o.Phase == "blocked" {
				cycle.Blocked.UnknownIntervals++
			}
		}
	}
}
func workbenchCycleRecordInWindow(o ProjectThreadDispatchOperation, target workbenchTarget, from, to *time.Time) bool {
	if o.OrganizationID != target.OrganizationID || o.UserID != target.UserID {
		return false
	}
	if to != nil && !o.CreatedAt.Before(*to) {
		return false
	}
	return from == nil || !dispatchTerminal(o.Phase) || !o.UpdatedAt.Before(*from)
}

func finishWorkbenchCycle(cycle *api.ProjectCycleMetrics) {
	for _, total := range []*api.DurationTotal{&cycle.Queued, &cycle.Blocked} {
		if total.OpenSince == nil {
			total.OpenSince = []time.Time{}
		}
		switch {
		case total.UnknownIntervals > 0:
			total.Status = "partial"
		case len(total.OpenSince) > 0:
			total.Status = "open"
		default:
			total.Status = "complete"
		}
	}
}
