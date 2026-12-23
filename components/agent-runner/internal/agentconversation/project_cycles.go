package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func accumulateTurnCycle(ctx context.Context, tx *sql.Tx, turn api.Turn, window analyticsWindow, observed time.Time, cycle *api.ProjectCycleMetrics) error {
	events, err := cycleTurnEvents(ctx, tx, turn.ID)
	if err != nil {
		return err
	}
	accumulateTurnDurations(turn, events, window, observed, cycle)
	accumulateQuestionWaits(events, window, observed, &cycle.Blocked)
	return nil
}

func accumulateTurnDurations(turn api.Turn, events []api.Event, window analyticsWindow, observed time.Time, cycle *api.ProjectCycleMetrics) {
	var started *time.Time
	for _, event := range events {
		if event.Type == "turn.running" {
			at := event.OccurredAt
			started = &at
			break
		}
	}
	if started != nil {
		addDuration(&cycle.Queued, &turn.CreatedAt, started, window, observed)
		addDuration(&cycle.Executing, started, turnExecutionEnd(turn), window, observed)
	} else if turn.Status == "queued" {
		addDuration(&cycle.Queued, &turn.CreatedAt, nil, window, observed)
	} else if turn.Status == "canceled" && turn.ExecutionStopped && turn.CompletedAt != nil {
		addDuration(&cycle.Queued, &turn.CreatedAt, turn.CompletedAt, window, observed)
	} else {
		cycle.Queued.UnknownIntervals++
		if turn.Status != "canceled" {
			cycle.Executing.UnknownIntervals++
		}
	}
}

func turnExecutionEnd(turn api.Turn) *time.Time {
	if turn.Status != "canceled" {
		return turn.CompletedAt
	}
	// Cancel 写的是请求时刻；原生资源仍占用到 StoppedAt。
	if turn.ExecutionStopped {
		return turn.StoppedAt
	}
	return nil
}

func cycleTurnEvents(ctx context.Context, tx *sql.Tx, turn string) (events []api.Event, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM events WHERE turn=? AND (
		json_extract(document,'$.type') IN ('turn.running','question.updated') OR
		(json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind') IN
		('input_required','question','tool','permission_resolved','completed','failed'))) ORDER BY sequence`, turn)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	events = []api.Event{}
	for rows.Next() {
		var raw []byte
		var event api.Event
		if err = rows.Scan(&raw); err != nil {
			break
		}
		if json.Unmarshal(raw, &event) != nil {
			err = ErrInvalid
			break
		}
		events = append(events, event)
	}
	if err == nil {
		err = rows.Err()
	}
	return events, err
}

func accumulateQuestionWaits(events []api.Event, window analyticsWindow, observed time.Time, total *api.DurationTotal) {
	state := questionWaitState{structured: map[string]time.Time{}, window: window, observed: observed, total: total}
	for _, event := range events {
		if event.Type == "question.updated" {
			state.addStructured(event)
			continue
		}
		state.addNative(event)
	}
	state.finish()
}

type questionWaitState struct {
	structured     map[string]time.Time
	structuredSeen bool
	nativeStart    *time.Time
	window         analyticsWindow
	observed       time.Time
	total          *api.DurationTotal
}

func (s *questionWaitState) addStructured(event api.Event) {
	s.structuredSeen = true
	var question struct{ ID, State string }
	if json.Unmarshal(event.Data, &question) != nil || question.ID == "" {
		s.total.UnknownIntervals++
		return
	}
	if question.State == "pending" {
		if _, exists := s.structured[question.ID]; !exists {
			s.structured[question.ID] = event.OccurredAt
		}
		return
	}
	if start, ok := s.structured[question.ID]; ok {
		addDuration(s.total, &start, &event.OccurredAt, s.window, s.observed)
		delete(s.structured, question.ID)
	}
}

func (s *questionWaitState) addNative(event api.Event) {
	if s.structuredSeen || event.Type != "agent.acp" {
		return
	}
	var data struct{ Kind string }
	if json.Unmarshal(event.Data, &data) != nil {
		s.total.UnknownIntervals++
		return
	}
	if data.Kind == "input_required" || data.Kind == "question" {
		if s.nativeStart == nil {
			at := event.OccurredAt
			s.nativeStart = &at
		}
	} else if s.nativeStart != nil {
		addDuration(s.total, s.nativeStart, &event.OccurredAt, s.window, s.observed)
		s.nativeStart = nil
	}
}

func (s *questionWaitState) finish() {
	for _, start := range s.structured {
		addDuration(s.total, &start, nil, s.window, s.observed)
	}
	if s.nativeStart != nil && !s.structuredSeen {
		addDuration(s.total, s.nativeStart, nil, s.window, s.observed)
	}
}

func accumulateReviewCycle(ctx context.Context, tx *sql.Tx, thread api.Thread, window analyticsWindow, observed time.Time, cycle *api.ProjectCycleMetrics) error {
	deliveries, err := readDeliveryRevisions(ctx, tx, thread.ID)
	if err != nil {
		return err
	}
	for _, group := range groupDeliveryGenerations(deliveries) {
		end, known, err := reviewEventTime(ctx, tx, thread, group.latest)
		if err != nil {
			return err
		}
		if !known {
			cycle.AwaitingReview.UnknownIntervals++
			continue
		}
		addDuration(&cycle.AwaitingReview, &group.start, end, window, observed)
	}
	return nil
}

func readDeliveryRevisions(ctx context.Context, tx *sql.Tx, thread string) (deliveries []api.DeliveryRevision, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM project_thread_deliveries WHERE thread=? ORDER BY rowid`, thread)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		var delivery api.DeliveryRevision
		if err = rows.Scan(&raw); err != nil {
			break
		}
		if json.Unmarshal(raw, &delivery) != nil {
			err = ErrInvalid
			break
		}
		deliveries = append(deliveries, delivery)
	}
	if err == nil {
		err = rows.Err()
	}
	return deliveries, err
}

type generationDelivery struct {
	start  time.Time
	latest api.DeliveryRevision
}

func groupDeliveryGenerations(deliveries []api.DeliveryRevision) map[uint64]generationDelivery {
	byGeneration := map[uint64]generationDelivery{}
	for _, delivery := range deliveries {
		if delivery.ExecutionStatus != "succeeded" {
			continue
		}
		group, exists := byGeneration[delivery.ExecutionGeneration]
		if !exists || delivery.CreatedAt.Before(group.start) {
			group.start = delivery.CreatedAt
		}
		group.latest = delivery
		byGeneration[delivery.ExecutionGeneration] = group
	}
	return byGeneration
}

func reviewEventTime(ctx context.Context, tx *sql.Tx, thread api.Thread, delivery api.DeliveryRevision) (*time.Time, bool, error) {
	var reviewID string
	err := tx.QueryRowContext(ctx, `SELECT id FROM project_thread_reviews WHERE thread=? AND json_extract(document,'$.deliveryId')=?
		AND json_extract(document,'$.deliveryDigest')=? ORDER BY rowid LIMIT 1`, thread.ID, delivery.ID, delivery.Digest).Scan(&reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM project_source_events WHERE project=? AND json_extract(document,'$.causationId')=? ORDER BY sequence LIMIT 1`, thread.ProjectID, "review:"+reviewID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var event api.ProjectSourceEvent
	if json.Unmarshal(raw, &event) != nil || event.OccurredAt.IsZero() {
		return nil, false, ErrInvalid
	}
	return &event.OccurredAt, true, nil
}

func addDuration(total *api.DurationTotal, start, end *time.Time, window analyticsWindow, observed time.Time) {
	left, known := durationStart(start, window)
	if !known {
		total.UnknownIntervals++
		return
	}
	end, open := durationEnd(end, window, observed, left, total)
	if open {
		return
	}
	right := *end
	if window.to != nil && right.After(*window.to) {
		right = *window.to
	}
	if right.Before(left) {
		if window.from == nil && window.to == nil {
			total.UnknownIntervals++
		}
		return
	}
	total.Milliseconds += right.Sub(left).Milliseconds()
}

func durationStart(start *time.Time, window analyticsWindow) (time.Time, bool) {
	if start == nil || start.IsZero() {
		return time.Time{}, false
	}
	if window.from != nil && start.Before(*window.from) {
		return *window.from, true
	}
	return *start, true
}

func durationEnd(end *time.Time, window analyticsWindow, observed, left time.Time, total *api.DurationTotal) (*time.Time, bool) {
	if end != nil {
		return end, false
	}
	if window.to != nil && !window.to.After(observed) {
		return window.to, false
	}
	if !observed.Before(left) {
		total.OpenSince = append(total.OpenSince, left)
	}
	return nil, true
}

func mergeCycle(dst *api.ProjectCycleMetrics, src api.ProjectCycleMetrics) {
	for _, pair := range []struct{ dst, src *api.DurationTotal }{
		{&dst.Queued, &src.Queued}, {&dst.Executing, &src.Executing},
		{&dst.Blocked, &src.Blocked}, {&dst.AwaitingReview, &src.AwaitingReview},
	} {
		pair.dst.Milliseconds += pair.src.Milliseconds
		pair.dst.OpenSince = append(pair.dst.OpenSince, pair.src.OpenSince...)
		pair.dst.UnknownIntervals += pair.src.UnknownIntervals
	}
}

func finishCycle(cycle *api.ProjectCycleMetrics) {
	for _, total := range []*api.DurationTotal{&cycle.Queued, &cycle.Executing, &cycle.Blocked, &cycle.AwaitingReview} {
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
