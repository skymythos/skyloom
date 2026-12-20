package taskqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type MergeRequestQuery struct {
	WorkspaceID, ProjectID string
	From, To               time.Time
	Page, Size             int
}

func (q MergeRequestQuery) Valid() bool {
	return (Query{WorkspaceID: q.WorkspaceID, Page: q.Page, Size: q.Size}).Valid() && !q.From.IsZero() && q.To.After(q.From) && q.To.Sub(q.From) <= 366*24*time.Hour
}

type MergeRequestSource struct {
	TaskID, Repository, CreatedByUserID, ConnectorID, Provider, URL string
	Number                                                          int
}
type MergeRequestItem struct {
	ID            string     `json:"id"`
	URL           string     `json:"url"`
	Provider      string     `json:"provider"`
	Number        int        `json:"number"`
	Title         string     `json:"title"`
	State         string     `json:"state"`
	CreatedAt     *time.Time `json:"createdAt,omitempty"`
	MergedAt      *time.Time `json:"mergedAt,omitempty"`
	ObservedAt    *time.Time `json:"observedAt,omitempty"`
	Stale         bool       `json:"stale"`
	SourceTaskIDs []string   `json:"sourceTaskIds"`
	ErrorCode     string     `json:"errorCode,omitempty"`
}
type MergeRequestReport struct {
	From                 time.Time          `json:"from"`
	To                   time.Time          `json:"to"`
	AsOf                 time.Time          `json:"asOf"`
	Coverage             string             `json:"coverage"`
	Total                int                `json:"total"`
	Known                int                `json:"known"`
	Stale                int                `json:"stale"`
	Unknown              int                `json:"unknown"`
	CreatedInPeriod      *int               `json:"createdInPeriod"`
	MergedInPeriod       *int               `json:"mergedInPeriod"`
	KnownCreatedInPeriod int                `json:"knownCreatedInPeriod"`
	KnownMergedInPeriod  int                `json:"knownMergedInPeriod"`
	Counts               map[string]int     `json:"counts"`
	Items                []MergeRequestItem `json:"items"`
}
type MergeRequestCache struct {
	Item              MergeRequestItem
	NextAttemptAt     time.Time
	ProviderUpdatedAt time.Time
}
type MergeRequestRepository interface {
	MergeRequestSources(context.Context, string, string) ([]MergeRequestSource, error)
	ReadMergeRequestCache(context.Context, string, string) (MergeRequestCache, bool, error)
	SaveMergeRequestCache(context.Context, string, string, MergeRequestCache) error
}
type MergeRequestReader func(context.Context, MergeRequestSource) (gitconnector.MergeRequestState, error)
type MergeRequestReporter struct {
	Repository MergeRequestRepository
	Authorize  func(context.Context, MergeRequestSource) error
	Read       MergeRequestReader
	Now        func() time.Time
}

// Report 的候选来自已授权 Workspace Task 全集，时间只约束 Provider 事件，不能按 Task 创建日期截断。
// 每次最多读取20个过期身份、并发4；其余明确保留 unknown/stale，绝不把未同步解释为关闭。
func (s MergeRequestReporter) Report(ctx context.Context, q MergeRequestQuery) (MergeRequestReport, error) {
	if !q.Valid() || s.Repository == nil || s.Read == nil || s.Authorize == nil {
		return MergeRequestReport{}, ErrInvalid
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	sources, err := s.Repository.MergeRequestSources(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return MergeRequestReport{}, err
	}
	groups, keys := groupMergeRequestSources(sources)
	return s.collectMergeRequests(ctx, q, now, groups, keys)
}

type mergeRequestJob struct {
	index             int
	key               string
	source            MergeRequestSource
	item              MergeRequestItem
	providerUpdatedAt time.Time
	dueAt             time.Time
}

func (s MergeRequestReporter) collectMergeRequests(ctx context.Context, q MergeRequestQuery, now time.Time, groups map[string][]MergeRequestSource, keys []string) (MergeRequestReport, error) {
	readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	authorized := s.authorizeSources(readCtx, groups, keys)
	items, jobs, err := s.loadMergeRequestJobs(ctx, q.WorkspaceID, now, groups, keys, authorized)
	if err != nil {
		return MergeRequestReport{}, err
	}
	if err = s.refreshMergeRequestJobs(ctx, readCtx, q.WorkspaceID, now, items, jobs); err != nil {
		return MergeRequestReport{}, err
	}
	if err = ctx.Err(); err != nil {
		return MergeRequestReport{}, err
	}
	return summarizeMergeRequests(q, now, items), nil
}

func (s MergeRequestReporter) authorizeSources(ctx context.Context, groups map[string][]MergeRequestSource, keys []string) map[string]MergeRequestSource {
	authorized := make(map[string]MergeRequestSource, len(keys))
	for _, key := range keys {
		for _, source := range groups[key] {
			if s.Authorize(ctx, source) == nil {
				authorized[key] = source
				break
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	return authorized
}

func mergeRequestBaseItem(key string, group []MergeRequestSource, source MergeRequestSource) MergeRequestItem {
	item := MergeRequestItem{ID: key, URL: source.URL, Provider: source.Provider, Number: source.Number, State: "unknown", SourceTaskIDs: []string{}}
	for _, v := range group {
		item.SourceTaskIDs = append(item.SourceTaskIDs, v.TaskID)
	}
	sort.Strings(item.SourceTaskIDs)
	return item
}

func (s MergeRequestReporter) loadMergeRequestJobs(ctx context.Context, workspace string, now time.Time, groups map[string][]MergeRequestSource, keys []string, authorized map[string]MergeRequestSource) ([]MergeRequestItem, []mergeRequestJob, error) {
	items := make([]MergeRequestItem, len(keys))
	jobs := make([]mergeRequestJob, 0, 20)
	for i, key := range keys {
		group := groups[key]
		source, ok := authorized[key]
		if !ok {
			item := mergeRequestBaseItem(key, group, group[0])
			item.ErrorCode = "credential_unavailable"
			items[i] = item
			continue
		}
		cached, found, err := s.Repository.ReadMergeRequestCache(ctx, workspace, key)
		if err != nil {
			return nil, nil, err
		}
		base := mergeRequestBaseItem(key, group, source)
		item := base
		if found {
			item = cached.Item
			item.ID = key
			item.SourceTaskIDs = base.SourceTaskIDs
		}
		item.Stale = item.Stale || item.ObservedAt != nil && !now.Before(item.ObservedAt.Add(5*time.Minute))
		items[i] = item
		if !found || !now.Before(cached.NextAttemptAt) {
			jobs = append(jobs, mergeRequestJob{index: i, key: key, source: source, item: item, providerUpdatedAt: cached.ProviderUpdatedAt, dueAt: cached.NextAttemptAt})
		}
	}
	jobs = prioritizeMergeRequestJobs(jobs)
	return items, jobs, nil
}

func prioritizeMergeRequestJobs(jobs []mergeRequestJob) []mergeRequestJob {
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].dueAt.Equal(jobs[j].dueAt) {
			return jobs[i].key < jobs[j].key
		}
		return jobs[i].dueAt.Before(jobs[j].dueAt)
	})
	if len(jobs) > 20 {
		jobs = jobs[:20]
	}
	return jobs
}

func (s MergeRequestReporter) refreshMergeRequestJobs(ctx, readCtx context.Context, workspace string, now time.Time, items []MergeRequestItem, jobs []mergeRequestJob) error {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	errs := make(chan error, len(jobs))
	for _, job := range jobs {
		safego.Go(&wg, "taskqueue.refresh_merge_request", func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-readCtx.Done():
				return
			}
			item, changed, err := s.refreshMergeRequest(ctx, readCtx, workspace, now, job)
			if err != nil {
				errs <- err
				return
			}
			if changed {
				items[job.index] = item
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	return nil
}

func (s MergeRequestReporter) refreshMergeRequest(ctx, readCtx context.Context, workspace string, now time.Time, job mergeRequestJob) (MergeRequestItem, bool, error) {
	callCtx, stop := context.WithTimeout(readCtx, 3*time.Second)
	defer stop()
	state, err := s.Read(callCtx, job.source)
	item := job.item
	next := now.Add(time.Minute)
	updated := job.providerUpdatedAt
	if err == nil {
		if !updated.IsZero() && state.UpdatedAt.Before(updated) {
			return item, false, nil
		}
		updated = state.UpdatedAt
		observed, created := now, state.CreatedAt
		item.URL, item.Title, item.State = state.URL, state.Title, state.State
		item.CreatedAt, item.MergedAt, item.ObservedAt = &created, state.MergedAt, &observed
		item.Stale = false
		item.ErrorCode = ""
		next = now.Add(5 * time.Minute)
	} else {
		item.Stale = item.ObservedAt != nil
		item.ErrorCode = mergeRequestError(err)
		var rateLimit *gitconnector.MergeRequestRateLimitError
		if errors.As(err, &rateLimit) && rateLimit.RetryAfter > time.Minute {
			next = now.Add(rateLimit.RetryAfter)
		}
	}
	err = s.Repository.SaveMergeRequestCache(ctx, workspace, job.key, MergeRequestCache{Item: item, NextAttemptAt: next, ProviderUpdatedAt: updated})
	return item, err == nil, err
}
func groupMergeRequestSources(sources []MergeRequestSource) (map[string][]MergeRequestSource, []string) {
	groups := map[string][]MergeRequestSource{}
	for _, source := range sources {
		key := mergeRequestIdentity(source)
		groups[key] = append(groups[key], source)
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return groups, keys
}

func mergeRequestIdentity(s MergeRequestSource) string {
	repository := strings.TrimSuffix(strings.TrimRight(s.Repository, "/"), ".git")
	if parsed, err := url.Parse(repository); err == nil && parsed.Host != "" {
		repository = strings.ToLower(parsed.Host) + parsed.EscapedPath()
	}
	if strings.EqualFold(s.Provider, "github") {
		repository = strings.ToLower(repository)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(s.Provider) + "\x00" + repository + "\x00" + strconv.Itoa(s.Number)))
	return hex.EncodeToString(sum[:])
}
func mergeRequestError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, gitconnector.ErrRemoteUnauthorized):
		return "unauthorized"
	case errors.Is(err, gitconnector.ErrMergeRequestNotFound):
		return "not_found_or_hidden"
	case errors.Is(err, gitconnector.ErrMergeRequestRateLimited):
		return "rate_limited"
	case errors.Is(err, gitconnector.ErrSecretUnavailable):
		return "credential_unavailable"
	default:
		return "provider_unavailable"
	}
}
func countMergeRequest(r *MergeRequestReport, q MergeRequestQuery, item MergeRequestItem) {
	if item.ObservedAt == nil {
		r.Unknown++
		r.Counts["unknown"]++
		return
	}
	if item.Stale {
		r.Stale++
		r.Counts["stale"]++
		return
	}
	r.Known++
	r.Counts[item.State]++
	if item.CreatedAt != nil && !item.CreatedAt.Before(q.From) && item.CreatedAt.Before(q.To) {
		r.KnownCreatedInPeriod++
	}
	if item.MergedAt != nil && !item.MergedAt.Before(q.From) && item.MergedAt.Before(q.To) {
		r.KnownMergedInPeriod++
	}
}

func summarizeMergeRequests(q MergeRequestQuery, now time.Time, items []MergeRequestItem) MergeRequestReport {
	r := MergeRequestReport{From: q.From, To: q.To, AsOf: now, Coverage: "readable_task_publications", Total: len(items), Counts: map[string]int{"draft": 0, "open": 0, "closed": 0, "merged": 0, "unknown": 0, "stale": 0}, Items: []MergeRequestItem{}}
	for _, item := range items {
		countMergeRequest(&r, q, item)
	}
	if r.Unknown+r.Stale == 0 {
		created, merged := r.KnownCreatedInPeriod, r.KnownMergedInPeriod
		r.CreatedInPeriod = &created
		r.MergedInPeriod = &merged
	}
	start := (q.Page - 1) * q.Size
	if start < len(items) {
		end := start + min(len(items)-start, q.Size)
		r.Items = items[start:end]
	}
	return r
}
