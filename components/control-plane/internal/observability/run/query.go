package observabilityrun

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

const MaxQueryRange = 90 * 24 * time.Hour

type Query struct {
	ProjectID       string
	ExcludePersonal bool
	Search          string
	TraceID         string
	WorkspaceID     string
	OwnerUserID     string
	WorkloadKind    string
	WorkloadID      string
	ModelID         string
	Status          string
	From            time.Time
	To              time.Time
	Offset          int
	Limit           int
	AsOf            time.Time
	SessionOnly     bool
}

type Page struct {
	Items []Run `json:"items"`
	Total int   `json:"total"`
}

type Summary struct {
	ToolCalls           int      `json:"toolCalls"`
	UnclassifiedTokens  int64    `json:"unclassifiedTokens"`
	Runs                int      `json:"runs"`
	Completed           int      `json:"completed"`
	Failed              int      `json:"failed"`
	Canceled            int      `json:"canceled"`
	Running             int      `json:"running"`
	KnownUsageRuns      int      `json:"knownUsageRuns"`
	UnknownUsageRuns    int      `json:"unknownUsageRuns"`
	KnownCostRuns       int      `json:"knownCostRuns"`
	UnknownCostRuns     int      `json:"unknownCostRuns"`
	InputTokens         int64    `json:"inputTokens"`
	OutputTokens        int64    `json:"outputTokens"`
	CacheReadTokens     int64    `json:"cacheReadTokens"`
	CacheWriteTokens    int64    `json:"cacheWriteTokens"`
	ReasoningTokens     int64    `json:"reasoningTokens"`
	EstimatedCostUSD    float64  `json:"estimatedCostUsd"`
	DurationMillis      int64    `json:"durationMillis"`
	DurationKnownRuns   int      `json:"durationKnownRuns"`
	DurationUnknownRuns int      `json:"durationUnknownRuns"`
	DurationP50Millis   *float64 `json:"durationP50Millis"`
	DurationP90Millis   *float64 `json:"durationP90Millis"`
	durations           []int64
}

type Bucket struct {
	Start   time.Time `json:"start"`
	Summary Summary   `json:"summary"`
}
type ModelCost struct {
	ModelID    string  `json:"modelId"`
	ProviderID string  `json:"providerId,omitempty"`
	Summary    Summary `json:"summary"`
}
type SessionAggregate struct {
	SessionID string  `json:"sessionId"`
	RunCount  int     `json:"runCount"`
	Summary   Summary `json:"summary"`
	LatestRun Run     `json:"latestRun"`
}
type SessionPage struct {
	Items []SessionAggregate `json:"items"`
	Total int                `json:"total"`
}

type WorkspaceReport struct {
	From           time.Time   `json:"from"`
	To             time.Time   `json:"to"`
	Timezone       string      `json:"timezone"`
	Bucket         string      `json:"bucket"`
	Summary        Summary     `json:"summary"`
	Buckets        []Bucket    `json:"buckets"`
	Models         []ModelCost `json:"models"`
	IndexEvidence  string      `json:"indexEvidence"`
	DetailEvidence string      `json:"detailEvidence"`
}

type queryRepository interface {
	Query(context.Context, Query, func(Run) error) (int, error)
}

func ValidateQuery(query Query) error {
	if strings.TrimSpace(query.WorkspaceID) == "" || query.From.IsZero() || query.To.IsZero() || !query.From.Before(query.To) || query.To.Sub(query.From) > MaxQueryRange {
		return errors.New("observability query requires workspace and a valid range of at most 90 days")
	}
	if query.Offset < 0 || query.Limit < 0 || query.Limit > 100 {
		return errors.New("observability query pagination is invalid")
	}
	if query.SessionOnly && strings.TrimSpace(query.OwnerUserID) == "" {
		return errors.New("session observability query requires an owner")
	}
	for _, value := range []string{query.WorkloadKind, query.Status, query.Search, query.TraceID, query.ProjectID} {
		if strings.ContainsAny(value, "\r\n\x00") {
			return errors.New("observability query filter is invalid")
		}
	}
	return nil
}

func (s *Service) Query(ctx context.Context, query Query) (Page, error) {
	if err := ValidateQuery(query); err != nil {
		return Page{}, err
	}
	query.AsOf = s.now().UTC()
	items := []Run{}
	total, err := s.walk(ctx, query, func(run Run) error { items = append(items, s.present(run)); return nil })
	return Page{Items: items, Total: total}, err
}

func (s *Service) Workspace(ctx context.Context, query Query, location *time.Location, bucket time.Duration) (WorkspaceReport, error) {
	if err := ValidateQuery(query); err != nil {
		return WorkspaceReport{}, err
	}
	if location == nil || bucket <= 0 {
		return WorkspaceReport{}, errors.New("timezone and bucket are required")
	}
	query.AsOf = s.now().UTC()
	query.Offset, query.Limit = 0, 0
	bucketName := "hour"
	if bucket == 24*time.Hour {
		bucketName = "day"
	}
	// Models is initialized rather than left nil: a Workspace with no Run in
	// the range must serialize as an empty array, not JSON null, so a client
	// can render the empty table without a null check.
	report := WorkspaceReport{From: query.From.UTC(), To: query.To.UTC(), Timezone: location.String(), Bucket: bucketName, Models: []ModelCost{}, IndexEvidence: "postgresql_run_index", DetailEvidence: "not_queried"}
	starts := bucketStarts(query.From, query.To, location, bucket)
	report.Buckets = make([]Bucket, len(starts))
	for i := range starts {
		report.Buckets[i].Start = starts[i]
	}
	models := map[string]*ModelCost{}
	var modelRuns []Run
	_, err := s.walk(ctx, query, func(run Run) error {
		addSummary(&report.Summary, run)
		if index := bucketIndex(starts, run.StartedAt, location); index >= 0 {
			addSummary(&report.Buckets[index].Summary, run)
		}
		modelRuns = append(modelRuns, run)
		return nil
	})
	if err != nil {
		return WorkspaceReport{}, err
	}
	if err = s.workspaceModels(ctx, query.WorkspaceID, modelRuns, models); err != nil {
		return WorkspaceReport{}, err
	}
	finalizeSummary(&report.Summary)
	for i := range report.Buckets {
		finalizeSummary(&report.Buckets[i].Summary)
	}
	for _, value := range models {
		finalizeSummary(&value.Summary)
		report.Models = append(report.Models, *value)
	}
	sort.Slice(report.Models, func(i, j int) bool {
		if report.Models[i].Summary.EstimatedCostUSD == report.Models[j].Summary.EstimatedCostUSD {
			return report.Models[i].ModelID < report.Models[j].ModelID
		}
		return report.Models[i].Summary.EstimatedCostUSD > report.Models[j].Summary.EstimatedCostUSD
	})
	return report, nil
}

// Sessions groups the caller's own conversational Runs by Conversation. It
// never returns the historical agent_cowork Runs of the retired assistant: they
// belong to a service user, not to a person.
func (s *Service) Sessions(ctx context.Context, query Query) (SessionPage, error) {
	query.WorkloadKind, query.SessionOnly = "", true
	if err := ValidateQuery(query); err != nil {
		return SessionPage{}, err
	}
	query.AsOf = s.now().UTC()
	offset, limit := query.Offset, query.Limit
	query.Offset, query.Limit = 0, 0
	grouped := map[string]*SessionAggregate{}
	_, err := s.walk(ctx, query, func(run Run) error {
		entry := grouped[run.WorkloadID]
		if entry == nil {
			entry = &SessionAggregate{SessionID: run.WorkloadID, LatestRun: s.present(run)}
			grouped[run.WorkloadID] = entry
		}
		entry.RunCount++
		addSummary(&entry.Summary, run)
		return nil
	})
	if err != nil {
		return SessionPage{}, err
	}
	items := make([]SessionAggregate, 0, len(grouped))
	for _, entry := range grouped {
		finalizeSummary(&entry.Summary)
		items = append(items, *entry)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].LatestRun.StartedAt.After(items[j].LatestRun.StartedAt) })
	total := len(items)
	start, end := offset, total
	if start > end {
		start = end
	}
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	return SessionPage{Items: items[start:end], Total: total}, nil
}

func (s *Service) walk(ctx context.Context, query Query, visit func(Run) error) (int, error) {
	batch := make([]Run, 0, 200)
	flush := func() error {
		if err := s.hydrateFacts(ctx, query.WorkspaceID, batch); err != nil {
			return err
		}
		for _, run := range batch {
			if err := visit(run); err != nil {
				return err
			}
		}
		batch = batch[:0]
		return nil
	}
	total, err := s.walkMetadata(ctx, query, func(run Run) error {
		batch = append(batch, run)
		if len(batch) == 200 {
			return flush()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, flush()
}

func (s *Service) walkMetadata(ctx context.Context, query Query, visit func(Run) error) (int, error) {
	if repository, ok := s.repository.(queryRepository); ok {
		return repository.Query(ctx, query, visit)
	}
	values, err := s.repository.List(ctx, query.WorkspaceID)
	if err != nil {
		return 0, err
	}
	filtered := make([]Run, 0, len(values))
	for _, run := range values {
		if matchesQuery(run, query) {
			filtered = append(filtered, run)
		}
	}
	sortRuns(filtered)
	total := len(filtered)
	start, end := query.Offset, len(filtered)
	if start > end {
		start = end
	}
	if query.Limit > 0 && start+query.Limit < end {
		end = start + query.Limit
	}
	for _, run := range filtered[start:end] {
		if err := visit(run); err != nil {
			return total, err
		}
	}
	return total, nil
}

// matchesQuery mirrors the PostgreSQL predicate. SessionOnly keeps the caller's
// own conversational Runs: the historical agent_cowork Runs are excluded because
// their owner is a service user, which has no personal Session. Those Runs stay
// visible in every other scope — the privacy fence below is scoped to
// development_machine, so a historical assistant Turn is never hidden from the
// Workspace.
func matchesQuery(run Run, query Query) bool {
	searchMatch := query.Search == "" || strings.Contains(strings.ToLower(strings.Join([]string{run.Title, run.RunID, run.TaskID, run.ModelID, run.TraceID}, " ")), strings.ToLower(query.Search))
	sessionMatch := !query.SessionOnly || ((run.WorkloadKind == WorkloadKindAssistant || run.WorkloadKind == WorkloadKindDevelopmentMachine) && run.OwnerUserID == query.OwnerUserID)
	return (!query.ExcludePersonal || (run.WorkloadKind != "" && run.WorkloadKind != WorkloadKindDevelopmentMachine)) && (query.ProjectID == "" || run.ProjectID == query.ProjectID) && searchMatch && (query.TraceID == "" || run.TraceID == query.TraceID) && sessionMatch && run.WorkspaceID == query.WorkspaceID && (query.AsOf.IsZero() || query.AsOf.Before(run.IndexExpiresAt) || run.PurgedAt != nil) && !run.StartedAt.Before(query.From) && run.StartedAt.Before(query.To) &&
		(query.OwnerUserID == "" || run.WorkloadKind != WorkloadKindDevelopmentMachine || run.OwnerUserID == query.OwnerUserID) &&
		(query.WorkloadKind == "" || run.WorkloadKind == query.WorkloadKind) && (query.WorkloadID == "" || run.WorkloadID == query.WorkloadID) &&
		(query.ModelID == "" || run.ModelID == query.ModelID) && (query.Status == "" || run.Status == query.Status)
}

func usageKnown(run Run) bool { return run.UsageKnown }

func addSummary(summary *Summary, run Run) {
	summary.Runs++
	summary.DurationMillis += max(run.DurationMillis, 0)
	if (run.Status == "completed" || run.Status == "failed" || run.Status == "canceled") && !run.StartedAt.IsZero() && run.EndedAt != nil && !run.EndedAt.Before(run.StartedAt) && run.DurationMillis >= 0 {
		summary.DurationKnownRuns++
		summary.durations = append(summary.durations, run.EndedAt.Sub(run.StartedAt).Milliseconds())
	} else {
		summary.DurationUnknownRuns++
	}
	switch run.Status {
	case "completed":
		summary.Completed++
	case "failed":
		summary.Failed++
	case "canceled":
		summary.Canceled++
	default:
		summary.Running++
	}
	if !usageKnown(run) {
		summary.UnknownUsageRuns++
	} else {
		summary.KnownUsageRuns++
	}
	summary.ToolCalls += run.ToolCalls
	summary.UnclassifiedTokens += run.UnclassifiedTokens
	summary.InputTokens += run.InputTokens
	summary.OutputTokens += run.OutputTokens
	summary.CacheReadTokens += run.CacheReadTokens
	summary.CacheWriteTokens += run.CacheWriteTokens
	summary.ReasoningTokens += run.ReasoningTokens
	// 部分缺价仍保留已知金额，覆盖率继续由 Known/UnknownCostRuns 表达。
	summary.EstimatedCostUSD += run.EstimatedCostUSD
	if run.CostKnown {
		summary.KnownCostRuns++
	} else {
		summary.UnknownCostRuns++
	}
}

func bucketStarts(from, to time.Time, location *time.Location, bucket time.Duration) []time.Time {
	local := from.In(location)
	start := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, location)
	if bucket == 24*time.Hour {
		start = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	}
	values := []time.Time{}
	for cursor := start; cursor.Before(to.In(location)); {
		values = append(values, cursor)
		if bucket == 24*time.Hour {
			cursor = cursor.AddDate(0, 0, 1)
		} else {
			cursor = cursor.Add(bucket)
		}
	}
	return values
}
func bucketIndex(starts []time.Time, value time.Time, location *time.Location) int {
	local := value.In(location)
	index := sort.Search(len(starts), func(i int) bool { return starts[i].After(local) })
	return index - 1
}

func finalizeSummary(summary *Summary) {
	if len(summary.durations) == 0 {
		return
	}
	slices.Sort(summary.durations)
	n := len(summary.durations)
	p50, p90 := float64(summary.durations[(n+1)/2-1]), float64(summary.durations[(9*n+9)/10-1])
	summary.DurationP50Millis, summary.DurationP90Millis = &p50, &p90
	summary.durations = nil
}

func sortRuns(filtered []Run) {
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].StartedAt.Equal(filtered[j].StartedAt) {
			return filtered[i].RunID > filtered[j].RunID
		}
		return filtered[i].StartedAt.After(filtered[j].StartedAt)
	})
}
