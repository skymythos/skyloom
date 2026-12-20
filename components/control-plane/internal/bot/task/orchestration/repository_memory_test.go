package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/google/uuid"
)

type memoryRecordRepository struct {
	mu            sync.Mutex
	records       map[string]persistedRecord
	jobs          map[string]creationJob
	idempotency   map[string]string
	contributions map[string]TaskMemoryContributionDelivery
	saveErr       error
	createErr     error
}

func newMemoryRecordRepository(records ...persistedRecord) *memoryRecordRepository {
	repository := &memoryRecordRepository{records: map[string]persistedRecord{}, jobs: map[string]creationJob{}, idempotency: map[string]string{}, contributions: map[string]TaskMemoryContributionDelivery{}}
	for _, record := range records {
		record = normalizePersistedRecord(record)
		repository.records[record.TaskID] = record
	}
	return repository
}

func creationIdempotencyIdentity(workspaceID, userID, key string) string {
	return workspaceID + "\x00" + userID + "\x00" + key
}

func (r *memoryRecordRepository) LookupCreation(_ context.Context, workspaceID, userID, key, digest string) (creationAcceptance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	runID, ok := r.idempotency[creationIdempotencyIdentity(workspaceID, userID, key)]
	if !ok {
		return creationAcceptance{}, errCreationJobUnavailable
	}
	job := r.jobs[runID]
	if job.RequestSHA256 != digest {
		return creationAcceptance{}, errCreationIdempotencyConflict
	}
	return creationAcceptance{Record: r.records[job.TaskID], Job: job}, nil
}

func (r *memoryRecordRepository) AcceptCreation(_ context.Context, request creationAcceptRequest) (creationAcceptance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := validateCreationAccept(request); err != nil {
		return creationAcceptance{}, err
	}
	identity := creationIdempotencyIdentity(request.Record.WorkspaceID, request.Record.Request.CreatedByUserID, request.IdempotencyKey)
	if runID, exists := r.idempotency[identity]; exists {
		job := r.jobs[runID]
		if job.RequestSHA256 != request.RequestSHA256 {
			return creationAcceptance{}, errCreationIdempotencyConflict
		}
		return creationAcceptance{Record: r.records[job.TaskID], Job: job}, nil
	}
	if r.createErr != nil {
		return creationAcceptance{}, r.createErr
	}
	if _, exists := r.records[request.Record.TaskID]; exists {
		return creationAcceptance{}, errRecordConflict
	}
	if _, exists := r.jobs[request.RunID]; exists {
		return creationAcceptance{}, errRecordConflict
	}
	for _, existing := range r.records {
		if existing.SandboxID == request.Record.SandboxID {
			return creationAcceptance{}, errRecordConflict
		}
	}
	record := normalizePersistedRecord(request.Record)
	record.Revision = 1
	now := time.Now().UTC()
	checkpoint := append(json.RawMessage(nil), request.InitialCheckpoint...)
	if len(checkpoint) == 0 {
		checkpoint = json.RawMessage(`{}`)
	}
	job := creationJob{
		RunID: request.RunID, TaskID: record.TaskID, WorkspaceID: record.WorkspaceID,
		CreatedByUserID: record.Request.CreatedByUserID, IdempotencyKey: request.IdempotencyKey,
		RequestSHA256: request.RequestSHA256, State: creationJobQueued, Step: request.InitialStep,
		AvailableAt: now, Checkpoint: checkpoint, AcceptedAt: now, UpdatedAt: now,
	}
	r.records[record.TaskID] = record
	r.jobs[job.RunID] = job
	r.idempotency[identity] = job.RunID
	return creationAcceptance{Record: record, Job: job}, nil
}

func (r *memoryRecordRepository) ClaimCreation(_ context.Context, request creationClaimRequest) (creationLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if request.WorkerID == "" || !validLeaseTTL(request.LeaseTTL) {
		return creationLease{}, errors.New("task creation worker and lease TTL are invalid")
	}
	now := time.Now().UTC()
	candidates := make([]creationJob, 0, len(r.jobs))
	for _, job := range r.jobs {
		if job.State == creationJobQueued && !job.AvailableAt.After(now) || job.State == creationJobLeased && job.LeaseUntil != nil && !job.LeaseUntil.After(now) {
			candidates = append(candidates, job)
		}
	}
	if len(candidates) == 0 {
		return creationLease{}, errCreationJobUnavailable
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].AvailableAt.Equal(candidates[j].AvailableAt) {
			return candidates[i].RunID < candidates[j].RunID
		}
		return candidates[i].AvailableAt.Before(candidates[j].AvailableAt)
	})
	job := candidates[0]
	until := now.Add(request.LeaseTTL)
	job.State = creationJobLeased
	job.Attempts++
	job.LeaseOwner = request.WorkerID
	job.LeaseToken = uuid.NewString()
	job.LeaseUntil = &until
	job.UpdatedAt = now
	r.jobs[job.RunID] = job
	return creationLease{Job: job, Record: r.records[job.TaskID]}, nil
}

func (r *memoryRecordRepository) RenewCreation(_ context.Context, lease creationLease, ttl time.Duration) (creationLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	job, exists := r.jobs[lease.Job.RunID]
	if !exists || !validLeaseTTL(ttl) || job.State != creationJobLeased || job.LeaseToken != lease.Job.LeaseToken || job.LeaseUntil == nil || !job.LeaseUntil.After(now) {
		return creationLease{}, errCreationLeaseLost
	}
	until := now.Add(ttl)
	job.LeaseUntil = &until
	job.UpdatedAt = now
	r.jobs[job.RunID] = job
	return creationLease{Job: job, Record: lease.Record}, nil
}

func (r *memoryRecordRepository) RetryCreation(_ context.Context, request creationRetryRequest) (creationAcceptance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, exists := r.records[request.TaskID]
	if !exists || record.WorkspaceID != request.WorkspaceID {
		return creationAcceptance{}, errRecordNotFound
	}
	job, exists := r.jobs[record.Creation.RunID]
	if !exists || job.State != creationJobFailed || record.Creation.Status != CreationFailed {
		return creationAcceptance{}, errCreationNotRetryable
	}
	now := time.Now().UTC()
	record.Creation.Status = CreationQueued
	record.Creation.Failure = nil
	record.Creation.RetryAt = nil
	record.Creation.CompletedAt = nil
	record.Creation.UpdatedAt = now
	record.Revision++
	job.State = creationJobQueued
	job.AvailableAt = now
	job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
	job.FailureCode, job.FailureMessage = "", ""
	job.CompletedAt = nil
	job.UpdatedAt = now
	r.records[record.TaskID] = record
	r.jobs[job.RunID] = job
	return creationAcceptance{Record: record, Job: job}, nil
}

func (r *memoryRecordRepository) CancelCreation(_ context.Context, request creationCancelRequest) (creationAcceptance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, exists := r.records[request.TaskID]
	if !exists || record.WorkspaceID != request.WorkspaceID {
		return creationAcceptance{}, errRecordNotFound
	}
	job, exists := r.jobs[record.Creation.RunID]
	if !exists {
		return creationAcceptance{}, errCreationJobUnavailable
	}
	switch job.State {
	case creationJobLeased:
		return creationAcceptance{}, errCreationRunning
	case creationJobSucceeded:
		return creationAcceptance{}, errCreationNotRetryable
	case creationJobCanceled:
		return creationAcceptance{Record: record, Job: job}, nil
	case creationJobQueued, creationJobFailed:
	default:
		return creationAcceptance{}, errCreationNotRetryable
	}
	now := time.Now().UTC()
	job.State = creationJobCanceled
	job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
	job.CompletedAt = &now
	job.UpdatedAt = now
	r.jobs[job.RunID] = job
	return creationAcceptance{Record: record, Job: job}, nil
}

func (r *memoryRecordRepository) ApplyCreation(_ context.Context, lease creationLease, update creationUpdate) (creationApplyResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	checkpoint, err := validateCreationUpdate(update)
	if err != nil {
		return creationApplyResult{}, err
	}
	now := time.Now().UTC()
	job, exists := r.jobs[lease.Job.RunID]
	if !exists || job.State != creationJobLeased || job.LeaseToken != lease.Job.LeaseToken || job.LeaseUntil == nil || !job.LeaseUntil.After(now) {
		return creationApplyResult{}, errCreationLeaseLost
	}
	current, exists := r.records[job.TaskID]
	if !exists || current.Revision != update.ExpectedRevision || update.Record.TaskID != job.TaskID || update.Record.WorkspaceID != job.WorkspaceID {
		return creationApplyResult{}, errRecordConflict
	}
	if r.saveErr != nil {
		return creationApplyResult{}, r.saveErr
	}
	record := normalizePersistedRecord(*update.Record)
	record.Revision = update.ExpectedRevision + 1
	job.Step = update.Step
	job.Checkpoint = append(json.RawMessage(nil), checkpoint...)
	job.UpdatedAt = now
	switch update.Disposition {
	case creationCheckpoint:
	case creationComplete:
		job.State = creationJobSucceeded
		job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
		job.FailureCode, job.FailureMessage = "", ""
		job.CompletedAt = &now
	case creationRetry:
		job.State = creationJobQueued
		job.AvailableAt = update.RetryAt
		job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
		job.FailureCode, job.FailureMessage = update.FailureCode, update.FailureMessage
	case creationFail:
		job.State = creationJobFailed
		job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
		job.FailureCode, job.FailureMessage = update.FailureCode, update.FailureMessage
		job.CompletedAt = &now
	}
	r.records[record.TaskID] = record
	r.jobs[job.RunID] = job
	return creationApplyResult{Record: record, Job: job}, nil
}

func (r *memoryRecordRepository) List(context.Context) ([]persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]persistedRecord, 0, len(r.records))
	for _, record := range r.records {
		values = append(values, record)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].TaskID > values[j].TaskID })
	return values, nil
}

func (r *memoryRecordRepository) Get(_ context.Context, taskID string) (persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, exists := r.records[taskID]
	if !exists {
		return persistedRecord{}, errRecordNotFound
	}
	return record, nil
}

func (r *memoryRecordRepository) Create(_ context.Context, record persistedRecord) (persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.createErr != nil {
		return persistedRecord{}, r.createErr
	}
	if _, exists := r.records[record.TaskID]; exists {
		return persistedRecord{}, errRecordConflict
	}
	record = normalizePersistedRecord(record)
	record.Revision = 1
	r.records[record.TaskID] = record
	return record, nil
}

func (r *memoryRecordRepository) Save(_ context.Context, record persistedRecord, expected uint64) (persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return persistedRecord{}, r.saveErr
	}
	current, exists := r.records[record.TaskID]
	if !exists || current.Revision != expected {
		return persistedRecord{}, errRecordConflict
	}
	record = normalizePersistedRecord(record)
	record.Revision = expected + 1
	r.records[record.TaskID] = record
	return record, nil
}

func (r *memoryRecordRepository) SaveTerminalWithMemoryContribution(_ context.Context, record persistedRecord, expected uint64, delivery TaskMemoryContributionDelivery) (persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return persistedRecord{}, r.saveErr
	}
	current, exists := r.records[record.TaskID]
	if !exists || current.Revision != expected || delivery.TaskID != record.TaskID || len(delivery.Artifacts) == 0 {
		return persistedRecord{}, errRecordConflict
	}
	record = normalizePersistedRecord(record)
	record.Revision = expected + 1
	r.records[record.TaskID] = record
	if _, exists := r.contributions[delivery.ID]; !exists {
		r.contributions[delivery.ID] = delivery
	}
	return record, nil
}

func (r *memoryRecordRepository) Delete(_ context.Context, taskID string, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.records[taskID]
	if !exists || current.Revision != expected {
		return errRecordConflict
	}
	delete(r.records, taskID)
	return nil
}

func (r *memoryRecordRepository) record(taskID string) (persistedRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, exists := r.records[taskID]
	if !exists {
		return persistedRecord{}, errors.New("record not found")
	}
	return record, nil
}

var _ recordRepository = (*memoryRecordRepository)(nil)
var _ creationRepository = (*memoryRecordRepository)(nil)
var _ terminalMemoryRepository = (*memoryRecordRepository)(nil)

func (r *memoryRecordRepository) ListPage(_ context.Context, query taskcontract.ListQuery) (taskRecordPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	records := []persistedRecord{}
	needle := strings.ToLower(strings.TrimSpace(query.Query))
	for _, record := range r.records {
		snapshot := listedSnapshot(record)
		if record.WorkspaceID == query.WorkspaceID && (query.Status == "" || snapshot.Status == query.Status) && (needle == "" || strings.Contains(strings.ToLower(record.Request.Title+" "+record.TaskID), needle)) {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].TaskID > records[j].TaskID })
	total := len(records)
	start := min((query.Page-1)*query.Size, total)
	end := min(start+query.Size, total)
	return taskRecordPage{Records: records[start:end], Total: total}, nil
}
