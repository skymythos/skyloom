package employee

import (
	"context"
	"slices"
	"sync"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// memoryEmployeeStore 同时实现 Store 与 VisibleStore，覆盖 owner 和 Workspace 共享可见范围。
type memoryEmployeeStore struct {
	mu       sync.Mutex
	rows     map[string]Instance
	receipts map[string]CommandReceipt
}

func newMemoryEmployeeStore(values ...Instance) *memoryEmployeeStore {
	store := &memoryEmployeeStore{rows: map[string]Instance{}, receipts: map[string]CommandReceipt{}}
	for _, value := range values {
		store.rows[value.EmployeeID] = value
	}
	return store
}

func (s *memoryEmployeeStore) Transaction(_ context.Context, owner string, run func(Transaction) error) error {
	if s == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return run(&memoryEmployeeTx{store: s, owner: owner})
}

func (s *memoryEmployeeStore) Get(_ context.Context, owner, id string) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(owner, id)
}

func (s *memoryEmployeeStore) List(_ context.Context, owner string, r ListRequest) ([]Instance, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(v Instance) bool { return v.OwnerUserID == owner }, r)
}

func (s *memoryEmployeeStore) GetVisible(_ context.Context, caller string, workspaces []string, id string) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.rows[id]
	if !ok || !visibleTo(value, caller, workspaces) {
		return Instance{}, ErrNotFound
	}
	return value, nil
}

func (s *memoryEmployeeStore) ListVisible(_ context.Context, caller string, workspaces []string, r ListRequest) ([]Instance, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(v Instance) bool { return visibleTo(v, caller, workspaces) }, r)
}

// SaveShare 模拟只写共享指针的 CAS 更新，配置 revision 保持不变。
func (s *memoryEmployeeStore) SaveShare(_ context.Context, owner, id, assetID, version string, employeeRevision, expectedRevision uint64, editor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.rows[id]
	if !ok || value.OwnerUserID != owner {
		return ErrNotFound
	}
	if value.Revision != expectedRevision {
		return ErrRevisionConflict
	}
	value.ShareAssetID, value.ShareVersion, value.ShareEmployeeRevision = assetID, version, employeeRevision
	value.LastEditorUserID = editor
	s.rows[id] = value
	return nil
}

func (s *memoryEmployeeStore) get(owner, id string) (Instance, error) {
	value, ok := s.rows[id]
	if !ok || value.OwnerUserID != owner {
		return Instance{}, ErrNotFound
	}
	return value, nil
}

func (s *memoryEmployeeStore) list(match func(Instance) bool, r ListRequest) ([]Instance, int, error) {
	items := []Instance{}
	for _, value := range s.rows {
		if match(value) && (r.Lifecycle == "" || value.Lifecycle == r.Lifecycle) && (r.Kind == "" || value.Kind == r.Kind) {
			items = append(items, value)
		}
	}
	return items, len(items), nil
}

func visibleTo(value Instance, caller string, workspaces []string) bool {
	if value.OwnerUserID == caller {
		return true
	}
	if value.Kind != Professional || value.AuthoringWorkspaceID == "" {
		return false
	}
	return slices.Contains(workspaces, value.AuthoringWorkspaceID)
}

type memoryEmployeeTx struct {
	store *memoryEmployeeStore
	owner string
}

func (t *memoryEmployeeTx) Get(id string) (Instance, error)        { return t.store.get(t.owner, id) }
func (t *memoryEmployeeTx) FindRoot() (Instance, error)            { return Instance{}, ErrNotFound }
func (t *memoryEmployeeTx) FindFormation(string) (Instance, error) { return Instance{}, ErrNotFound }
func (t *memoryEmployeeTx) Save(value Instance) error {
	if value.OwnerUserID != t.owner {
		return ErrForbidden
	}
	prior, exists := t.store.rows[value.EmployeeID]
	if exists && prior.Revision+1 != value.Revision {
		return ErrRevisionConflict
	}
	t.store.rows[value.EmployeeID] = value
	return nil
}
func (t *memoryEmployeeTx) Receipt(key string) (CommandReceipt, error) {
	value, ok := t.store.receipts[t.owner+"|"+key]
	if !ok {
		return CommandReceipt{}, ErrNotFound
	}
	return value, nil
}
func (t *memoryEmployeeTx) SaveReceipt(key string, value CommandReceipt) error {
	t.store.receipts[t.owner+"|"+key] = value
	return nil
}

// memoryCultivationStore 以 employee 为锁粒度模拟真实 Postgres 的 CAS 与命令回执。
type memoryCultivationStore struct {
	mu       sync.Mutex
	rows     map[string]Cultivation
	receipts map[string]CultivationReceipt
}

func newMemoryCultivationStore() *memoryCultivationStore {
	return &memoryCultivationStore{rows: map[string]Cultivation{}, receipts: map[string]CultivationReceipt{}}
}

func (s *memoryCultivationStore) Load(_ context.Context, employeeID string) (Cultivation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.rows[employeeID]
	if !ok {
		return Cultivation{}, ErrNotFound
	}
	return normalizeCultivation(value), nil
}

func (s *memoryCultivationStore) Transaction(_ context.Context, employeeID string, run func(CultivationTransaction) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return run(&memoryCultivationTx{store: s, employeeID: employeeID})
}

type memoryCultivationTx struct {
	store      *memoryCultivationStore
	employeeID string
}

func (t *memoryCultivationTx) Load() (Cultivation, error) {
	value, ok := t.store.rows[t.employeeID]
	if !ok {
		return Cultivation{}, ErrNotFound
	}
	return normalizeCultivation(value), nil
}
func (t *memoryCultivationTx) Save(value Cultivation, expected uint64) error {
	prior, exists := t.store.rows[t.employeeID]
	if exists != (expected > 0) || exists && prior.Revision != expected {
		return ErrRevisionConflict
	}
	value.EmployeeID, value.Revision = t.employeeID, expected+1
	t.store.rows[t.employeeID] = value
	return nil
}
func (t *memoryCultivationTx) Receipt(key string) (CultivationReceipt, error) {
	value, ok := t.store.receipts[t.employeeID+"|"+key]
	if !ok {
		return CultivationReceipt{}, ErrNotFound
	}
	return value, nil
}
func (t *memoryCultivationTx) SaveReceipt(key string, value CultivationReceipt) error {
	t.store.receipts[t.employeeID+"|"+key] = value
	return nil
}

type fixedPlanner struct{ changes []CultivationChange }

func (p fixedPlanner) PlanCultivation(context.Context, iam.Principal, CultivationPlanRequest) ([]CultivationChange, error) {
	return p.changes, nil
}

type fixedSkillPublisher struct{}

func (fixedSkillPublisher) PublishCultivationSkill(_ context.Context, _ iam.Principal, value Instance, change CultivationChange, _ ExecutionScope) (CapabilityRef, error) {
	return CapabilityRef{Kind: "skill", AssetID: "skill-" + change.ID, Name: "employee-" + value.EmployeeID + "-" + change.ID, Version: "1.0.0", Digest: "sha256:test"}, nil
}

func testEmployee(owner, workspace string) Instance {
	now := time.Unix(0, 0).UTC()
	return Instance{EmployeeID: "emp", OwnerUserID: owner, Kind: Professional, DisplayName: "员工", Lifecycle: Active, Revision: 1, AuthoringWorkspaceID: workspace, AuthorUserID: owner, LastEditorUserID: owner, Configuration: &Configuration{Instructions: "old instructions", Capabilities: []CapabilityRef{}}, CreatedAt: now, UpdatedAt: now}
}

func iamPrincipal(id, workspace string) iam.Principal {
	if workspace == "" {
		return iam.Principal{SubjectID: id}
	}
	return iam.Principal{SubjectID: id, WorkspaceIDs: []string{workspace}}
}
