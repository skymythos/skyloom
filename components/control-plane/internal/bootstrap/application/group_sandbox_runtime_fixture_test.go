package application

import (
	"context"
	"sync"
	"testing"

	runtime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// Keep storage and authorization real; only Kubernetes I/O is substituted.
type routedGroupProvider struct {
	executionFakeProvider
	mu      sync.Mutex
	handle  sandbox.Handle
	volume  sandbox.PersistentWorkspaceStatus
	deleted bool
}

func (p *routedGroupProvider) Create(_ context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.handle = sandbox.Handle{ID: "group-pod", TaskID: spec.TaskID, InstallationID: spec.InstallationID}
	return p.handle, nil
}

func (p *routedGroupProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deleted || p.handle.ID == "" {
		return sandbox.Status{}, sandbox.ErrNotFound
	}
	return sandbox.Status{Ready: true, Phase: sandbox.PhaseRunning, Endpoint: "http://127.0.0.1:8081"}, nil
}

func (p *routedGroupProvider) Delete(context.Context, sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deleted = true
	return nil
}

func (p *routedGroupProvider) List(context.Context) ([]sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deleted || p.handle.ID == "" {
		return nil, nil
	}
	return []sandbox.Handle{p.handle}, nil
}

func (p *routedGroupProvider) EnsurePersistentWorkspace(_ context.Context, volume sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.volume.Identity == "" {
		p.volume = sandbox.PersistentWorkspaceStatus{Reference: volume.Reference, Identity: "persistent-volume-uid", Ready: true}
	}
	return p.volume, nil
}

func (p *routedGroupProvider) GetPersistentWorkspace(context.Context, string) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.volume.Identity == "" {
		return sandbox.PersistentWorkspaceStatus{}, sandbox.ErrNotFound
	}
	return p.volume, nil
}

func (p *routedGroupProvider) DeletePersistentWorkspace(context.Context, string, string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volume = sandbox.PersistentWorkspaceStatus{}
	return nil
}

type routedGroupActivity struct{}

func (routedGroupActivity) ActiveExecutions(context.Context, string, string) (bool, error) {
	return false, nil
}

func newRoutedGroupService(t *testing.T, f *groupExecutionFixture) (*runtime.Service, *runtime.PostgresRepository) {
	t.Helper()
	store := f.x.receipts.(postgresGroupExecutions)
	repo := runtime.NewPostgresRepository(store.pool)
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	cleaner, _ := newApplicationGroupCleaner(t, f)
	service, err := runtime.New(runtime.Config{Repository: repo, Provider: &routedGroupProvider{},
		Authorization: groupSandboxAuthorization{groups: f.service, principals: groupIMIdentityFixture{f.p}},
		Cleanup:       cleaner, Activity: routedGroupActivity{}, Runtime: runtime.RuntimeConfig{InstallationID: "fusion-local", Image: executionTestDevelopmentImage, TemplateRef: builtinGroupSandboxTemplateRef}})
	if err != nil {
		t.Fatal(err)
	}
	return service, repo
}
