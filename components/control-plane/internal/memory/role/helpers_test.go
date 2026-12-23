package rolememory

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

var fixedNow = time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)

// policyAuthorizer 可按需拒绝或制造依赖故障，并记录调用。
type policyAuthorizer struct {
	mu      sync.Mutex
	denyAll bool
	failure error
	actions []Action
}

func (p *policyAuthorizer) AuthorizeRoleMemory(_ context.Context, _ identity.Principal, action Action, _ Scope) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.actions = append(p.actions, action)
	if p.failure != nil {
		return p.failure
	}
	if p.denyAll {
		return ErrForbidden
	}
	return nil
}

func (p *policyAuthorizer) set(deny bool, failure error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.denyAll, p.failure = deny, failure
}

func (p *policyAuthorizer) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.actions)
}

// invocationStates 是可控的执行状态权威。
type invocationStates struct {
	mu       sync.Mutex
	terminal map[string]bool
	failure  error
	queries  int
}

func newStates() *invocationStates { return &invocationStates{terminal: map[string]bool{}} }

func (s *invocationStates) IsTerminal(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries++
	if s.failure != nil {
		return false, s.failure
	}
	return s.terminal[id], nil
}

func (s *invocationStates) set(id string, terminal bool, failure error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.terminal[id], s.failure = terminal, failure
}

// spyBackend 统计对权威后端的任何访问。
type spyBackend struct {
	projectmemory.Backend
	calls atomic.Int64
}

func (s *spyBackend) ListProjectMemories(ctx context.Context, scope projectmemory.Scope, includeDisabled bool) ([]api.ProjectMemory, error) {
	s.calls.Add(1)
	return s.Backend.ListProjectMemories(ctx, scope, includeDisabled)
}

func (s *spyBackend) ApplyProjectMemory(ctx context.Context, command projectmemory.Command) (api.ProjectMemory, error) {
	s.calls.Add(1)
	return s.Backend.ApplyProjectMemory(ctx, command)
}

func spy(store *Store) *spyBackend {
	backend := &spyBackend{Backend: store.backend}
	store.backend = backend
	return backend
}

func testRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func openStore(t *testing.T, root string, mutate func(*Config)) *Store {
	t.Helper()
	backend, _ := recordstest.New(recordstest.Config{Root: root})
	config := Config{Backend: recallFixture{backend}, Records: backend, Authorizer: &policyAuthorizer{}, Now: func() time.Time { return fixedNow }}
	if mutate != nil {
		mutate(&config)
	}
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func principal(id string) identity.Principal {
	return identity.Principal{SubjectID: id, Status: identity.UserActive}
}

func userAudience(id string) Audience { return Audience{Kind: AudienceUser, ID: id} }

func prefScope(owner, agent string) Scope {
	return Scope{AgentID: agent, Kind: KindPreference, Audience: userAudience(owner)}
}

func bizScope(owner, agent, workspace, project string) Scope {
	return Scope{AgentID: agent, Kind: KindBusiness, Audience: userAudience(owner), WorkspaceID: workspace, ProjectID: project}
}

func frameFor(owner, agent, workspace, project string) Frame {
	return Frame{Query: "current task", OwnerID: owner, AgentID: agent, Release: ReleaseRef{ReleaseID: "release-one", ReleaseDigest: "sha256:digest-one"}, Audience: userAudience(owner), WorkspaceID: workspace, ProjectID: project}
}

func mustPut(t *testing.T, store *Store, owner string, scope Scope, id, title, content string) Entry {
	t.Helper()
	entry, err := store.Put(t.Context(), principal(owner), PutRequest{Scope: scope, EntryID: id, Title: title, Content: content, IdempotencyKey: "create-" + id, Origin: OriginUser})
	if err != nil {
		t.Fatalf("put %s: %v", id, err)
	}
	return entry
}

func mustFreeze(t *testing.T, store *Store, owner, invocation string, frame Frame) Snapshot {
	t.Helper()
	snapshot, err := store.Freeze(t.Context(), principal(owner), invocation, frame)
	if err != nil {
		t.Fatalf("freeze %s: %v", invocation, err)
	}
	return snapshot
}

func listIDs(t *testing.T, store *Store, owner string, scope Scope) []string {
	t.Helper()
	entries, err := store.List(t.Context(), principal(owner), scope, false)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// start 让多个 goroutine 在同一时刻起跑，增加真实交错。
func start(count int, work func(index int)) {
	var ready, done sync.WaitGroup
	gate := make(chan struct{})
	for index := range count {
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Done()
			<-gate
			work(index)
		}()
	}
	ready.Wait()
	close(gate)
	done.Wait()
}

// 授权/快照测试控制检索边界；不在内存替身中模拟语义相关性。
type recallFixture struct{ *recordstest.Store }

func (f recallFixture) Recall(ctx context.Context, scope projectmemory.Scope, _ string, limit int) ([]api.ProjectMemory, error) {
	rows, err := f.ListProjectMemories(ctx, scope, false)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows[:min(len(rows), limit)], err
}
