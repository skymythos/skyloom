package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type analyticsWindow struct{ from, to *time.Time }

func parseAnalyticsWindow(raw json.RawMessage) (analyticsWindow, error) {
	if len(raw) == 0 {
		return analyticsWindow{}, nil
	}
	var input struct{ From, To string }
	if json.Unmarshal(raw, &input) != nil {
		return analyticsWindow{}, ErrInvalid
	}
	window := analyticsWindow{}
	for _, endpoint := range []struct {
		text string
		dest **time.Time
	}{{input.From, &window.from}, {input.To, &window.to}} {
		if endpoint.text == "" {
			continue
		}
		value, err := time.Parse(time.RFC3339Nano, endpoint.text)
		if err != nil {
			return analyticsWindow{}, ErrInvalid
		}
		utc := value.UTC()
		*endpoint.dest = &utc
	}
	if window.from != nil && window.to != nil && !window.from.Before(*window.to) {
		return analyticsWindow{}, ErrInvalid
	}
	return window, nil
}

func (w analyticsWindow) contains(at time.Time) bool {
	return !at.IsZero() && (w.from == nil || !at.Before(*w.from)) && (w.to == nil || at.Before(*w.to))
}

func (s *Store) projectAnalytics(ctx context.Context, tx *sql.Tx, request api.Request, threads []api.Thread) (api.ProjectAnalytics, error) {
	window, err := parseAnalyticsWindow(request.Value)
	if err != nil {
		return api.ProjectAnalytics{}, err
	}
	result := api.ProjectAnalytics{From: window.from, To: window.to, ObservedAt: time.Now().UTC(), Threads: []api.ThreadAnalytics{}}
	for _, thread := range threads {
		value, acceptedCost, err := s.threadAnalytics(ctx, tx, thread, window, result.ObservedAt)
		if err != nil {
			return result, err
		}
		result.Threads = append(result.Threads, value)
		mergeThreadAnalytics(&result, value)
		mergeCost(&result.AcceptedCost, acceptedCost)
	}
	finishAnalytics(&result.Cost, &result.Tokens, &result.Cycle)
	finishCost(&result.AcceptedCost)
	return result, nil
}

func (s *Store) threadAnalytics(ctx context.Context, tx *sql.Tx, thread api.Thread, window analyticsWindow, observed time.Time) (api.ThreadAnalytics, api.RuntimeCost, error) {
	value := api.ThreadAnalytics{ThreadID: thread.ID}
	acceptedCost := api.RuntimeCost{}
	turns, err := allThreadTurns(ctx, tx, thread.ID)
	if err != nil {
		return value, acceptedCost, err
	}
	accepted, acceptanceUnknown, err := acceptedThreadGenerations(ctx, tx, thread.ID, window.to)
	if err != nil {
		return value, acceptedCost, err
	}
	for _, turn := range turns {
		if !turnIntersectsWindow(turn, window) {
			continue
		}
		value.Turns++
		turnCost := api.RuntimeCost{}
		turnTokens := api.ProjectTokenUsage{}
		if err = accumulateTurnUsage(ctx, tx, turn, window, &turnCost, &turnTokens); err != nil {
			return value, acceptedCost, err
		}
		mergeCost(&value.Cost, turnCost)
		mergeTokens(&value.Tokens, turnTokens)
		if accepted[turn.ExecutionGeneration] {
			mergeCost(&acceptedCost, turnCost)
		}
		if err = accumulateTurnCycle(ctx, tx, turn, window, observed, &value.Cycle); err != nil {
			return value, acceptedCost, err
		}
	}
	if err = accumulateReviewCycle(ctx, tx, thread, window, observed, &value.Cycle); err != nil {
		return value, acceptedCost, err
	}
	if acceptanceUnknown {
		acceptedCost.UnknownSamples++
	}
	finishAnalytics(&value.Cost, &value.Tokens, &value.Cycle)
	return value, acceptedCost, nil
}

func allThreadTurns(ctx context.Context, tx *sql.Tx, thread string) (turns []api.Turn, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM turns WHERE conversation=? ORDER BY ordinal`, thread)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	turns = []api.Turn{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			break
		}
		var turn api.Turn
		if json.Unmarshal(raw, &turn) != nil {
			err = ErrInvalid
			break
		}
		turns = append(turns, turn)
	}
	if err == nil {
		err = rows.Err()
	}
	return turns, err
}

func acceptedThreadGenerations(ctx context.Context, tx *sql.Tx, thread string, until *time.Time) (accepted map[uint64]bool, unknown bool, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.document,e.document FROM project_thread_reviews r
		JOIN project_threads th ON th.id=r.thread
		LEFT JOIN project_source_events e ON e.project=th.project AND json_extract(e.document,'$.causationId')='review:'||r.id
		WHERE r.thread=? ORDER BY r.rowid`, thread)
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	accepted = map[uint64]bool{}
	for rows.Next() {
		var raw []byte
		var source []byte
		if err = rows.Scan(&raw, &source); err != nil {
			break
		}
		review, include, uncertain, parseErr := acceptedReview(raw, source, until)
		if parseErr != nil {
			err = parseErr
			break
		}
		if uncertain {
			unknown = true
		}
		if include {
			accepted[review.ExecutionGeneration] = review.Status == api.ThreadReviewAccepted
		}
	}
	if err == nil {
		err = rows.Err()
	}
	return accepted, unknown, err
}

func acceptedReview(raw, source []byte, until *time.Time) (api.ThreadReview, bool, bool, error) {
	var review api.ThreadReview
	if json.Unmarshal(raw, &review) != nil {
		return review, false, false, ErrInvalid
	}
	if until == nil {
		return review, true, false, nil
	}
	if len(source) == 0 {
		return review, false, true, nil
	}
	var event api.ProjectSourceEvent
	if json.Unmarshal(source, &event) != nil || event.OccurredAt.IsZero() {
		return review, false, false, ErrInvalid
	}
	return review, event.OccurredAt.Before(*until), false, nil
}

func turnIntersectsWindow(turn api.Turn, window analyticsWindow) bool {
	if window.to != nil && !turn.CreatedAt.Before(*window.to) {
		return false
	}
	end := turn.CompletedAt
	if turn.Status == "canceled" {
		end = turn.StoppedAt
	}
	return window.from == nil || end == nil || end.After(*window.from)
}

type usageSamples struct {
	times     map[uint64]time.Time
	calls     []native.Event
	total     *native.Event
	completed *native.Event
}

func accumulateTurnUsage(ctx context.Context, tx *sql.Tx, turn api.Turn, window analyticsWindow, cost *api.RuntimeCost, tokens *api.ProjectTokenUsage) error {
	samples, err := readTurnUsageSamples(ctx, tx, turn.ID, window)
	if err != nil {
		return err
	}
	if samples.total != nil {
		addTurnTotalUsage(samples, cost, tokens)
		return nil
	}
	// AppendNative 按原生事件序号幂等；model_call 是独立调用，不能按数值去重。
	if len(samples.calls) > 0 {
		for _, call := range samples.calls {
			addUsageSample(call, cost, tokens)
		}
		return nil
	}
	if samples.completed != nil {
		addCompletedUsage(*samples.completed, cost, tokens)
		return nil
	}
	cost.UnknownSamples++
	tokens.Status = "unknown"
	return nil
}

func addTurnTotalUsage(samples usageSamples, cost *api.RuntimeCost, tokens *api.ProjectTokenUsage) {
	addTokenSample(*samples.total, tokens)
	if samples.total.ReportedCostUSD != nil || len(samples.calls) == 0 {
		addCostSample(*samples.total, cost)
		return
	}
	for _, call := range samples.calls {
		addCostSample(call, cost)
	}
}

func addCompletedUsage(completed native.Event, cost *api.RuntimeCost, tokens *api.ProjectTokenUsage) {
	if completed.InputTokens == 0 && completed.OutputTokens == 0 && completed.ReportedCostUSD == nil {
		cost.UnknownSamples++
		tokens.Status = "unknown"
		return
	}
	addUsageSample(completed, cost, tokens)
}

func readTurnUsageSamples(ctx context.Context, tx *sql.Tx, turn string, window analyticsWindow) (samples usageSamples, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind') IN ('usage','completed','failed') ORDER BY sequence`, turn)
	if err != nil {
		return samples, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			break
		}
		envelope, usage, parseErr := parseUsageSample(raw)
		if parseErr != nil {
			err = parseErr
			break
		}
		if !window.contains(envelope.OccurredAt) {
			continue
		}
		if samples.times == nil {
			samples.times = map[uint64]time.Time{}
		}
		samples.times[usage.Sequence] = envelope.OccurredAt
		samples.add(usage)
	}
	if err == nil {
		err = rows.Err()
	}
	return samples, err
}

func parseUsageSample(raw []byte) (api.Event, native.Event, error) {
	var envelope api.Event
	if json.Unmarshal(raw, &envelope) != nil {
		return envelope, native.Event{}, ErrInvalid
	}
	var usage native.Event
	if json.Unmarshal(envelope.Data, &usage) != nil {
		return envelope, usage, ErrInvalid
	}
	return envelope, usage, nil
}

func (samples *usageSamples) add(usage native.Event) {
	switch {
	case usage.Kind == "usage" && usage.UsageScope == "model_call":
		samples.calls = append(samples.calls, usage)
	case usage.Kind == "usage" && usage.UsageScope == "turn":
		samples.total = &usage
	case usage.Kind == "completed" || usage.Kind == "failed":
		samples.completed = &usage
	}
}

func addUsageSample(usage native.Event, cost *api.RuntimeCost, tokens *api.ProjectTokenUsage) {
	addTokenSample(usage, tokens)
	addCostSample(usage, cost)
}

func addTokenSample(usage native.Event, tokens *api.ProjectTokenUsage) {
	tokens.InputTokens += int64(usage.InputTokens)
	tokens.OutputTokens += int64(usage.OutputTokens)
	// 对外 output 桶包含 reasoning；原生标记为独立桶时在此归一化一次。
	if !usage.ReasoningIncludedInOutput {
		tokens.OutputTokens += int64(usage.ReasoningTokens)
	}
	tokens.ReasoningTokens += int64(usage.ReasoningTokens)
	tokens.CacheReadTokens += int64(usage.CacheReadTokens)
	tokens.CacheWriteTokens += int64(usage.CacheWriteTokens)
	if tokens.Status == "" {
		tokens.Status = "complete"
	}
}

func addCostSample(usage native.Event, cost *api.RuntimeCost) {
	if usage.ReportedCostUSD == nil || *usage.ReportedCostUSD < 0 || math.IsNaN(*usage.ReportedCostUSD) || math.IsInf(*usage.ReportedCostUSD, 0) {
		cost.UnknownSamples++
		return
	}
	if cost.KnownAmountUSD == nil {
		zero := 0.0
		cost.KnownAmountUSD = &zero
	}
	*cost.KnownAmountUSD += *usage.ReportedCostUSD
	cost.KnownSamples++
}

func mergeThreadAnalytics(project *api.ProjectAnalytics, thread api.ThreadAnalytics) {
	mergeCost(&project.Cost, thread.Cost)
	mergeTokens(&project.Tokens, thread.Tokens)
	mergeCycle(&project.Cycle, thread.Cycle)
}

func mergeCost(dst *api.RuntimeCost, src api.RuntimeCost) {
	dst.KnownSamples += src.KnownSamples
	dst.UnknownSamples += src.UnknownSamples
	if src.KnownAmountUSD != nil {
		if dst.KnownAmountUSD == nil {
			zero := 0.0
			dst.KnownAmountUSD = &zero
		}
		*dst.KnownAmountUSD += *src.KnownAmountUSD
	}
}

func mergeTokens(dst *api.ProjectTokenUsage, src api.ProjectTokenUsage) {
	dst.InputTokens += src.InputTokens
	dst.OutputTokens += src.OutputTokens
	dst.ReasoningTokens += src.ReasoningTokens
	dst.CacheReadTokens += src.CacheReadTokens
	dst.CacheWriteTokens += src.CacheWriteTokens
	if dst.Status == "" {
		dst.Status = src.Status
	} else if dst.Status != src.Status {
		dst.Status = "partial"
	}
}

func finishCost(cost *api.RuntimeCost) {
	cost.Currency, cost.Source = "USD", "runtime_reported"
	switch {
	case cost.UnknownSamples == 0 && cost.KnownSamples > 0:
		cost.Status = "complete"
	case cost.KnownSamples > 0:
		cost.Status = "partial"
	default:
		cost.Status = "unknown"
	}
}

func finishAnalytics(cost *api.RuntimeCost, tokens *api.ProjectTokenUsage, cycle *api.ProjectCycleMetrics) {
	finishCost(cost)
	if tokens.Status == "" {
		tokens.Status = "unknown"
	}
	finishCycle(cycle)
}
