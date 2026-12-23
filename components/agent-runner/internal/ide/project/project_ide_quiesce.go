package project

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

var (
	ErrWorkspaceBusy  = errors.New("project IDE still has active clients or is starting")
	ErrWorkspaceDirty = errors.New("project IDE has unsaved buffers")
)

func (host *Host) SetAccessGuard(guard func(context.Context, string, string) error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.accessGuard = guard
}

func (host *Host) checkAccess(ctx context.Context, workspaceID, conversationID string) error {
	host.mu.Lock()
	guard := host.accessGuard
	host.mu.Unlock()
	if guard == nil {
		return nil
	}
	return guard(ctx, workspaceID, conversationID)
}

// release 必须覆盖整个目录清理，防止新的 IDE 进程在删除期间启动。
func (host *Host) QuiesceWorkspace(ctx context.Context, workspaceID, root string, discardChanges bool) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if workspaceID == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, errors.New("invalid project IDE workspace")
	}
	key := projectIDEKey(host.generation, workspaceID, root)
	instance, release, err := host.reserveQuiescence(key, discardChanges)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		host.clearWorkspacePreviews(key)
		return release, nil
	}
	if err = instance.process.Stop(); err != nil {
		release()
		return nil, err
	}
	if err = instance.control.Close(); err != nil {
		release()
		return nil, err
	}
	host.mu.Lock()
	if host.instances[key] == instance {
		delete(host.instances, key)
	}
	host.mu.Unlock()
	host.clearWorkspacePreviews(key)
	return release, nil
}

func (host *Host) reserveQuiescence(key string, discardChanges bool) (*projectIDEInstance, func(), error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.closing || host.quiescing[key] || host.previewActive[key] != 0 {
		return nil, nil, ErrWorkspaceBusy
	}
	instance := host.instances[key]
	if instance != nil {
		if instance.process == nil || instance.active != 0 {
			return nil, nil, ErrWorkspaceBusy
		}
		if !discardChanges && instance.control.hasDirtyClients() {
			return nil, nil, ErrWorkspaceDirty
		}
	}
	if host.quiescing == nil {
		host.quiescing = make(map[string]bool)
		host.epochs = make(map[string]uint64)
	}
	host.epochs[key]++
	host.quiescing[key] = true
	var once sync.Once
	release := func() {
		once.Do(func() {
			host.mu.Lock()
			delete(host.quiescing, key)
			host.mu.Unlock()
		})
	}
	return instance, release, nil
}

type workspaceAdmissionKey struct{}
type workspaceAdmission struct {
	key   string
	epoch uint64
}

func (host *Host) workspaceAdmission(ctx context.Context, key string) context.Context {
	host.mu.Lock()
	defer host.mu.Unlock()
	return context.WithValue(ctx, workspaceAdmissionKey{}, workspaceAdmission{key: key, epoch: host.epochs[key]})
}

func (host *Host) admissionCurrent(ctx context.Context, key string) bool {
	admission, bound := ctx.Value(workspaceAdmissionKey{}).(workspaceAdmission)
	return !bound || admission.key == key && admission.epoch == host.epochs[key]
}

func (host *Host) clearWorkspacePreviews(key string) {
	host.mu.Lock()
	defer host.mu.Unlock()
	for scope := range host.previews {
		if scope.projectKey == key {
			delete(host.previews, scope)
		}
	}
}

func (host *Host) acquirePreview(ctx context.Context, key, conversation string, port int) (runnerv1.ProjectPreviewRegistration, func(), error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.closing || host.quiescing[key] || !host.admissionCurrent(ctx, key) {
		return runnerv1.ProjectPreviewRegistration{}, nil, ErrWorkspaceBusy
	}
	registration, found := host.previews[projectIDEPreviewScope{projectKey: key, conversationID: conversation}][port]
	if !found {
		return registration, nil, errors.New("preview port is not registered")
	}
	if host.previewActive == nil {
		host.previewActive = make(map[string]int)
	}
	host.previewActive[key]++
	var once sync.Once
	return registration, func() {
		once.Do(func() {
			host.mu.Lock()
			host.previewActive[key]--
			if host.previewActive[key] == 0 {
				delete(host.previewActive, key)
			}
			host.mu.Unlock()
		})
	}, nil
}
