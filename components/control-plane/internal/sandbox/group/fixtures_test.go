package group

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var errInjected = errors.New("injected failure")
var errDenied = errors.New("membership denied")

type memoryRepository struct {
	mu       sync.Mutex
	records  map[string][]byte
	failSave func(Record) bool
}
type memorySession struct {
	repo *memoryRepository
	id   string
}

func (s *memorySession) LifecycleContext(ctx context.Context) context.Context {
	return sandbox.WithLifecycleOperation(ctx, 1, func(check context.Context) error { return check.Err() })
}

func (r *memoryRepository) WithGroup(ctx context.Context, id string, fn func(Session) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(&memorySession{repo: r, id: id})
}
func (r *memoryRepository) List(context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for id := range r.records {
		ids = append(ids, id)
	}
	return ids, nil
}
func (s *memorySession) Load(context.Context) (Record, error) {
	raw, ok := s.repo.records[s.id]
	if !ok {
		return Record{}, ErrNotFound
	}
	var r Record
	err := json.Unmarshal(raw, &r)
	return r, err
}
func (s *memorySession) Save(_ context.Context, r Record) error {
	if s.repo.failSave != nil && s.repo.failSave(r) {
		return errInjected
	}
	raw, err := json.Marshal(r)
	if err == nil {
		s.repo.records[s.id] = raw
	}
	return err
}

type fakeAuthorization struct {
	mu        sync.Mutex
	owner     string
	members   map[string]bool
	dissolved bool
	claimErr  error
}

func (a *fakeAuthorization) RequireMember(_ context.Context, _, user string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dissolved || !a.members[user] {
		return errDenied
	}
	return nil
}
func (a *fakeAuthorization) ClaimAdministrator(ctx context.Context, group, user string) error {
	if err := a.RequireMember(ctx, group, user); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.claimErr != nil {
		return a.claimErr
	}
	if a.owner == "" {
		a.owner = user
	}
	return nil
}
func (a *fakeAuthorization) RequireAdministrator(ctx context.Context, group, user string) error {
	if err := a.RequireMember(ctx, group, user); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.owner != user {
		return errDenied
	}
	return nil
}
func (a *fakeAuthorization) TransferAdministrator(ctx context.Context, group, from, to string) error {
	if err := a.RequireAdministrator(ctx, group, from); err != nil {
		return err
	}
	if err := a.RequireMember(ctx, group, to); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.owner = to
	return nil
}
func (a *fakeAuthorization) RequireDissolved(context.Context, string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.dissolved {
		return errDenied
	}
	return nil
}

type fakeActivity struct {
	active bool
	err    error
}

func (a *fakeActivity) ActiveExecutions(context.Context, string, string) (bool, error) {
	return a.active, a.err
}

type fakeCleaner struct {
	calls int
	err   error
}

func (c *fakeCleaner) DeleteGroupData(context.Context, string) error { c.calls++; return c.err }

type fakeProvider struct {
	spec                                           sandbox.SandboxSpec
	handle                                         sandbox.Handle
	workspace                                      sandbox.PersistentWorkspaceStatus
	creates, stops, starts, deletes, volumeDeletes int
	ready, runtimeExists                           bool
	createErr, startErr, stopErr, deleteErr        error
	createEntered, createRelease                   chan struct{}
	asyncDelete                                    bool
}

func (p *fakeProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	if err := spec.Validate(); err != nil {
		return sandbox.Handle{}, err
	}
	if p.createEntered != nil {
		close(p.createEntered)
		p.createEntered = nil
		select {
		case <-p.createRelease:
		case <-ctx.Done():
			return sandbox.Handle{}, ctx.Err()
		}
	}
	if !p.runtimeExists {
		p.creates++
		p.runtimeExists = true
		p.spec = spec
		p.handle = sandbox.Handle{ID: spec.SandboxID, TaskID: spec.TaskID, InstallationID: spec.InstallationID}
	} else {
		old, _ := p.spec.SpecDigest()
		next, _ := spec.SpecDigest()
		if old != next {
			return sandbox.Handle{}, errors.New("immutable spec changed")
		}
	}
	return p.handle, p.createErr
}
func (p *fakeProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	if !p.runtimeExists {
		return sandbox.Status{}, sandbox.ErrNotFound
	}
	return sandbox.Status{Ready: p.ready, Phase: sandbox.PhaseRunning, Endpoint: "http://runner:8081", PodIP: "10.0.0.8", RunnerAccess: sandbox.RunnerAccess{Endpoint: "http://route:8081", Mode: sandbox.RunnerAccessDirect, Generation: 1}}, nil
}
func (p *fakeProvider) List(context.Context) ([]sandbox.Handle, error) {
	if p.runtimeExists {
		return []sandbox.Handle{p.handle}, nil
	}
	return nil, nil
}
func (p *fakeProvider) Bind(context.Context, sandbox.Handle, string, string) error { return nil }
func (p *fakeProvider) Delete(context.Context, sandbox.Handle) error {
	p.deletes++
	if p.deleteErr != nil {
		return p.deleteErr
	}
	if !p.asyncDelete {
		p.runtimeExists = false
	}
	return nil
}
func (p *fakeProvider) Stop(context.Context, sandbox.Handle) error {
	p.stops++
	if p.stopErr != nil {
		return p.stopErr
	}
	p.ready = false
	return nil
}
func (p *fakeProvider) Start(context.Context, sandbox.Handle) error {
	p.starts++
	if p.startErr != nil {
		return p.startErr
	}
	p.ready = true
	return nil
}
func (p *fakeProvider) EnsurePersistentWorkspace(_ context.Context, w sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	if p.workspace.Identity == "" {
		p.workspace = sandbox.PersistentWorkspaceStatus{Reference: w.Reference, Identity: "volume-uid", Ready: true, Bootstrap: &sandbox.WorkspaceBootstrapRef{OwnerID: w.BootstrapOwnerID, EnvironmentID: w.BootstrapEnvironmentID, Nonce: strings.Repeat("a", 64), Identity: "volume-uid"}}
	}
	return p.workspace, nil
}
func (p *fakeProvider) GetPersistentWorkspace(context.Context, string) (sandbox.PersistentWorkspaceStatus, error) {
	if p.workspace.Identity == "" {
		return sandbox.PersistentWorkspaceStatus{}, sandbox.ErrNotFound
	}
	return p.workspace, nil
}
func (p *fakeProvider) DeletePersistentWorkspace(_ context.Context, _, identity string) error {
	if p.runtimeExists {
		return errors.New("runtime still exists before volume deletion")
	}
	if identity != p.workspace.Identity {
		return errors.New("wrong volume identity")
	}
	p.volumeDeletes++
	p.workspace = sandbox.PersistentWorkspaceStatus{}
	return nil
}

type fixture struct {
	s        *Service
	repo     *memoryRepository
	p        *fakeProvider
	auth     *fakeAuthorization
	activity *fakeActivity
	cleaner  *fakeCleaner
	now      time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{repo: &memoryRepository{records: map[string][]byte{}}, p: &fakeProvider{ready: true}, auth: &fakeAuthorization{members: map[string]bool{"alice": true, "bob": true}}, activity: &fakeActivity{}, cleaner: &fakeCleaner{}, now: time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)}
	var err error
	f.s, err = New(Config{Repository: f.repo, Provider: f.p, Authorization: f.auth, Activity: f.activity, Cleanup: f.cleaner,
		Runtime:     RuntimeConfig{InstallationID: "fusion-local", Image: "registry.example/runner@sha256:" + strings.Repeat("b", 64), TemplateRef: "group-runner-v1"},
		IdleTimeout: time.Minute, LeaseTTL: 2 * time.Minute, Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *fixture) acquire(t *testing.T, user string) Access {
	t.Helper()
	a, err := f.s.Acquire(t.Context(), "group-a", user)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func (f *fixture) record(t *testing.T) Record {
	t.Helper()
	var record Record
	err := f.repo.WithGroup(t.Context(), "group-a", func(session Session) error { var err error; record, err = session.Load(t.Context()); return err })
	if err != nil {
		t.Fatal(err)
	}
	return record
}
