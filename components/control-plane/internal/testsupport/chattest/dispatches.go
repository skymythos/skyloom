package chattest

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

type MemoryProjectDispatchRepository struct {
	Mu                    sync.Mutex
	Records               map[string]workspaceagent.DispatchRecord
	current               map[string]string
	served                map[string]time.Time
	RunnerAuthorities     map[string]*native.ProjectDispatchAuthority
	RunnerDecisions       map[string][]api.ProjectDispatchDecision
	RunnerRegistrations   map[string]api.ProjectDispatchRecord
	runnerDecisionApplied map[string]bool
}

func NewMemoryProjectDispatchRepository() *MemoryProjectDispatchRepository {
	return &MemoryProjectDispatchRepository{
		Records: map[string]workspaceagent.DispatchRecord{},
		current: map[string]string{},
		served:  map[string]time.Time{},
	}
}

func copyDispatch(r workspaceagent.DispatchRecord) workspaceagent.DispatchRecord {
	data, _ := json.Marshal(r)
	var out workspaceagent.DispatchRecord
	_ = json.Unmarshal(data, &out)
	return out
}

func (r *MemoryProjectDispatchRepository) CreateDispatch(_ context.Context, value workspaceagent.DispatchRecord) (workspaceagent.DispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.RunnerAuthorities[workspaceagent.DispatchScopeKey(value.Operation)] != nil {
		return value, workspaceagent.ErrConflict
	}
	if old, ok := r.Records[value.Operation.ID]; ok {
		if old.InputSHA256 != value.InputSHA256 {
			return old, workspaceagent.ErrIdempotencyConflict
		}
		return copyDispatch(old), nil
	}
	key := workspaceagent.DispatchWorkKey(value.Operation)
	if id := r.current[key]; id != "" {
		if err := workspaceagent.ValidNextDispatch(r.Records[id].Operation, value.Operation); err != nil {
			return copyDispatch(r.Records[id]), workspaceagent.ErrConflict
		}
	} else if value.Operation.ExpectedRevision != 0 {
		return value, workspaceagent.ErrConflict
	}
	current := make(map[string]workspaceagent.DispatchRecord, len(r.current))
	for _, id := range r.current {
		record := r.Records[id]
		if workspaceagent.DispatchScopeKey(record.Operation) == workspaceagent.DispatchScopeKey(value.Operation) {
			current[record.Operation.WorkItemID] = record
		}
	}
	if err := workspaceagent.ValidateDispatchDependencies(value.Operation, current); err != nil {
		return value, err
	}
	r.Records[value.Operation.ID] = copyDispatch(value)
	r.current[key] = value.Operation.ID
	return copyDispatch(value), nil
}

func (r *MemoryProjectDispatchRepository) GetDispatch(_ context.Context, id string) (workspaceagent.DispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	v, ok := r.Records[id]
	if !ok {
		return v, workspaceagent.ErrNotFound
	}
	return copyDispatch(v), nil
}

func (r *MemoryProjectDispatchRepository) ClaimDispatch(_ context.Context, now time.Time, ttl time.Duration) (workspaceagent.DispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	var selected workspaceagent.DispatchRecord
	selectedID := ""
	for id, v := range r.Records {
		if !workspaceagent.DispatchRunnable(v.Operation.Phase) || v.AvailableAt.After(now) || v.LeaseUntil.After(now) {
			continue
		}
		if selectedID == "" || dispatchClaimLess(v, id, selected, selectedID, r.served, now) {
			selected, selectedID = v, id
		}
	}
	if selectedID == "" {
		return workspaceagent.DispatchRecord{}, workspaceagent.ErrNotFound
	}
	selected.Fence++
	selected.LeaseUntil = now.Add(ttl)
	r.Records[selectedID] = selected
	r.served[dispatchProjectQueueKey(selected.Operation)] = now
	return copyDispatch(selected), nil
}

func dispatchProjectQueueKey(o workspaceagent.ProjectThreadDispatchOperation) string {
	return workspaceagent.DispatchHash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID})
}

func dispatchClaimScore(o workspaceagent.ProjectThreadDispatchOperation, availableAt, now time.Time) int {
	age := 0
	if !availableAt.IsZero() && now.After(availableAt) {
		age = int(math.Min(1000000, math.Floor(now.Sub(availableAt).Seconds())))
	}
	return min(1000000, o.Priority+age)
}

func dispatchClaimLess(a workspaceagent.DispatchRecord, aid string, b workspaceagent.DispatchRecord, bid string, served map[string]time.Time, now time.Time) bool {
	aServed, bServed := served[dispatchProjectQueueKey(a.Operation)], served[dispatchProjectQueueKey(b.Operation)]
	if !aServed.Equal(bServed) {
		return aServed.Before(bServed)
	}
	aScore, bScore := dispatchClaimScore(a.Operation, a.AvailableAt, now), dispatchClaimScore(b.Operation, b.AvailableAt, now)
	if aScore != bScore {
		return aScore > bScore
	}
	if !a.AvailableAt.Equal(b.AvailableAt) {
		return a.AvailableAt.Before(b.AvailableAt)
	}
	return aid < bid
}

func (r *MemoryProjectDispatchRepository) SaveDispatch(_ context.Context, v workspaceagent.DispatchRecord, revision, fence uint64, release bool) (workspaceagent.DispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	old, ok := r.Records[v.Operation.ID]
	if !ok {
		return v, workspaceagent.ErrNotFound
	}
	if old.Operation.Revision != revision {
		return old, workspaceagent.ErrConflict
	}
	if fence > 0 && (old.Fence != fence || !old.LeaseUntil.After(time.Now())) {
		return old, workspaceagent.ErrLeaseLost
	}
	if fence == 0 {
		v.Fence = old.Fence + 1
	}
	workspaceagent.DispatchSaveRevision(&v, old, revision, fence)
	if release {
		v.LeaseUntil = time.Time{}
	}
	r.Records[v.Operation.ID] = copyDispatch(v)
	return copyDispatch(v), nil
}

func (r *MemoryProjectDispatchRepository) ListDispatches(_ context.Context, user, workspace, project, parent string) ([]workspaceagent.DispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := []workspaceagent.DispatchRecord{}
	for _, v := range r.Records {
		o := v.Operation
		if o.UserID == user && o.WorkspaceID == workspace && o.ProjectID == project && o.ParentConversationID == parent {
			values = append(values, copyDispatch(v))
		}
	}
	return values, nil
}

func (r *MemoryProjectDispatchRepository) ClaimRunnerDispatchAuthority(_ context.Context, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	key := workspaceagent.RunnerAuthorityKey(scope)
	if r.RunnerAuthorities == nil {
		r.RunnerAuthorities = map[string]*native.ProjectDispatchAuthority{}
	}
	if value, exists := r.RunnerAuthorities[key]; exists {
		if value == nil {
			return nil, nil
		}
		return new(*value), nil
	}
	for _, record := range r.Records {
		if workspaceagent.DispatchScopeKey(record.Operation) == key {
			r.RunnerAuthorities[key] = nil
			return nil, nil
		}
	}
	scope.Epoch = 1
	r.RunnerAuthorities[key] = new(scope)
	return new(scope), nil
}

func (r *MemoryProjectDispatchRepository) RunnerDispatchAuthority(_ context.Context, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if value := r.RunnerAuthorities[workspaceagent.RunnerAuthorityKey(scope)]; value != nil {
		return new(*value), nil
	}
	return nil, nil
}

func (r *MemoryProjectDispatchRepository) RunnerDispatchAuthorities(context.Context) ([]native.ProjectDispatchAuthority, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := []native.ProjectDispatchAuthority{}
	for _, value := range r.RunnerAuthorities {
		if value != nil {
			values = append(values, *value)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		return workspaceagent.RunnerAuthorityKey(values[i]) < workspaceagent.RunnerAuthorityKey(values[j])
	})
	return values, nil
}

func (r *MemoryProjectDispatchRepository) RecordRunnerDispatchDecision(_ context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) error {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	key := workspaceagent.RunnerAuthorityKey(scope)
	value := r.RunnerAuthorities[key]
	if value == nil || *value != scope {
		return workspaceagent.ErrForbidden
	}
	command, digest := workspaceagent.RunnerDecisionKey(q)
	for _, previous := range r.RunnerDecisions[key] {
		oldKey, oldDigest := workspaceagent.RunnerDecisionKey(previous)
		if command == oldKey {
			if digest != oldDigest {
				return workspaceagent.ErrIdempotencyConflict
			}
			return nil
		}
		if r.runnerDecisionApplied[key+":"+oldKey] && runnerDecisionBlocksApproval(previous, q) {
			return workspaceagent.ErrConflict
		}
	}
	if r.RunnerDecisions == nil {
		r.RunnerDecisions = map[string][]api.ProjectDispatchDecision{}
	}
	r.RunnerDecisions[key] = append(r.RunnerDecisions[key], q)
	return nil
}

func runnerDecisionBlocksApproval(previous, q api.ProjectDispatchDecision) bool {
	return previous.WorkItemID == q.WorkItemID && previous.OperationRevision == q.OperationRevision && previous.Decision != "approve" && q.Decision == "approve"
}

func (r *MemoryProjectDispatchRepository) RunnerDispatchDecisionReplay(_ context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) (bool, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	key, digest := workspaceagent.RunnerDecisionKey(q)
	for _, previous := range r.RunnerDecisions[workspaceagent.RunnerAuthorityKey(scope)] {
		oldKey, oldDigest := workspaceagent.RunnerDecisionKey(previous)
		if key == oldKey {
			if digest != oldDigest {
				return false, workspaceagent.ErrIdempotencyConflict
			}
			return true, nil
		}
	}
	return false, nil
}

func (r *MemoryProjectDispatchRepository) RunnerDispatchApproved(_ context.Context, scope native.ProjectDispatchAuthority, operation api.ProjectDispatchOperation) (bool, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := r.RunnerDecisions[workspaceagent.RunnerAuthorityKey(scope)]
	for _, value := range slices.Backward(values) {
		key, _ := workspaceagent.RunnerDecisionKey(value)
		if !r.runnerDecisionApplied[workspaceagent.RunnerAuthorityKey(scope)+":"+key] {
			continue
		}
		if value.WorkItemID == operation.WorkItemID && value.OperationRevision == operation.OperationRevision {
			return value.Decision == "approve" && value.RequestSHA256 == operation.RequestSHA256 && projectdispatch.ID(scope, operation.ProjectDispatchRequest) == operation.ID, nil
		}
	}
	return false, nil
}

func (r *MemoryProjectDispatchRepository) ApplyRunnerDispatchDecision(_ context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) error {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	key, digest := workspaceagent.RunnerDecisionKey(q)
	for _, value := range r.RunnerDecisions[workspaceagent.RunnerAuthorityKey(scope)] {
		previous, hash := workspaceagent.RunnerDecisionKey(value)
		if previous != key || hash != digest {
			continue
		}
		if r.runnerDecisionApplied == nil {
			r.runnerDecisionApplied = map[string]bool{}
		}
		r.runnerDecisionApplied[workspaceagent.RunnerAuthorityKey(scope)+":"+key] = true
		return nil
	}
	return workspaceagent.ErrNotFound
}

func (r *MemoryProjectDispatchRepository) PendingRunnerDispatchDecisions(_ context.Context, scope native.ProjectDispatchAuthority, id string) ([]api.ProjectDispatchDecision, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := []api.ProjectDispatchDecision{}
	for _, value := range r.RunnerDecisions[workspaceagent.RunnerAuthorityKey(scope)] {
		key, _ := workspaceagent.RunnerDecisionKey(value)
		request := api.ProjectDispatchRequest{WorkspaceID: value.WorkspaceID, ProjectID: value.ProjectID, ParentConversationID: value.ParentConversationID, WorkItemID: value.WorkItemID, OperationRevision: value.OperationRevision}
		if projectdispatch.ID(scope, request) == id && !r.runnerDecisionApplied[workspaceagent.RunnerAuthorityKey(scope)+":"+key] {
			values = append(values, value)
		}
	}
	return values, nil
}

func (r *MemoryProjectDispatchRepository) RunnerDispatchRegistration(_ context.Context, scope native.ProjectDispatchAuthority, id string) (api.ProjectDispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	value, ok := r.RunnerRegistrations[workspaceagent.RunnerAuthorityKey(scope)+":"+id]
	if !ok {
		return value, workspaceagent.ErrNotFound
	}
	return copyRunnerRegistration(value), nil
}

func (r *MemoryProjectDispatchRepository) SaveRunnerDispatchRegistration(_ context.Context, value api.ProjectDispatchRecord) (api.ProjectDispatchRecord, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.RunnerRegistrations == nil {
		r.RunnerRegistrations = map[string]api.ProjectDispatchRecord{}
	}
	key := workspaceagent.RunnerAuthorityKey(value.Authority) + ":" + value.Operation.ID
	if stored, ok := r.RunnerRegistrations[key]; ok {
		if stored.InputSHA256 != value.InputSHA256 {
			return stored, workspaceagent.ErrIdempotencyConflict
		}
		return copyRunnerRegistration(stored), nil
	}
	r.RunnerRegistrations[key] = copyRunnerRegistration(value)
	return copyRunnerRegistration(value), nil
}

func copyRunnerRegistration(value api.ProjectDispatchRecord) api.ProjectDispatchRecord {
	var out api.ProjectDispatchRecord
	_ = json.Unmarshal(workspaceagent.DispatchPayload(value), &out)
	return out
}

func (r *MemoryProjectDispatchRepository) SetRecordForTest(id string, record workspaceagent.DispatchRecord) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.Records[id] = record
}

func (r *MemoryProjectDispatchRepository) RecordForTest(id string) (workspaceagent.DispatchRecord, bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	v, ok := r.Records[id]
	return v, ok
}
