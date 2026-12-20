package project

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
)

type workspaceRequest struct {
	key    string
	cancel context.CancelFunc
	done   chan struct{}
}

// bindProcessLifetime 让 Host 关闭时取消子进程，返回同时解除订阅的幂等取消函数。
func (host *Host) bindProcessLifetime(cancel context.CancelFunc) context.CancelFunc {
	stopHost := context.AfterFunc(host.ctx, cancel)
	return func() { stopHost(); cancel() }
}

func (host *Host) beginWorkspaceRequest(ctx context.Context, key string) (context.Context, func(), error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.closing || host.quiescing[key] || !host.admissionCurrent(ctx, key) {
		return ctx, nil, ErrWorkspaceBusy
	}
	if host.requests == nil {
		host.requests = map[*workspaceRequest]struct{}{}
	}
	bounded, cancel := context.WithCancel(ctx)
	request := &workspaceRequest{key: key, cancel: cancel, done: make(chan struct{})}
	host.requests[request] = struct{}{}
	finish := sync.OnceFunc(func() {
		cancel()
		host.mu.Lock()
		defer host.mu.Unlock()
		delete(host.requests, request)
		close(request.done)
	})
	return bounded, finish, nil
}

// ForceQuiesceWorkspace 为永久删除取消目标 IDE、预览及启动请求，并等待进程和请求退出。
// 返回预约覆盖目录清理；晚到启动由 epoch 拒绝，不会在删除后重建项目运行副本。
func (host *Host) ForceQuiesceWorkspace(ctx context.Context, workspace, root string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if workspace == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, errors.New("invalid project IDE workspace")
	}
	key := projectIDEKey(host.generation, workspace, root)
	instance, requests, release, err := host.reserveForcedWorkspace(key)
	if err != nil {
		return nil, err
	}
	if err = host.drainForcedWorkspace(ctx, instance, requests); err != nil {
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

func (host *Host) drainForcedWorkspace(ctx context.Context, instance *projectIDEInstance, requests []*workspaceRequest) error {
	for _, request := range requests {
		request.cancel()
	}
	if instance != nil {
		if err := host.stopForcedWorkspace(ctx, instance); err != nil {
			return err
		}
	}
	return waitWorkspaceRequests(ctx, requests)
}

func (host *Host) reserveForcedWorkspace(key string) (*projectIDEInstance, []*workspaceRequest, func(), error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.closing || host.quiescing[key] {
		return nil, nil, nil, ErrWorkspaceBusy
	}
	if host.quiescing == nil {
		host.quiescing = map[string]bool{}
		host.epochs = map[string]uint64{}
	}
	host.epochs[key]++
	host.quiescing[key] = true
	var requests []*workspaceRequest
	for request := range host.requests {
		if request.key == key {
			requests = append(requests, request)
		}
	}
	release := sync.OnceFunc(func() {
		host.mu.Lock()
		defer host.mu.Unlock()
		delete(host.quiescing, key)
	})
	return host.instances[key], requests, release, nil
}

func (host *Host) stopForcedWorkspace(ctx context.Context, instance *projectIDEInstance) error {
	if instance.cancel != nil {
		instance.cancel()
	}
	select {
	case <-instance.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	host.mu.Lock()
	process, control, stopErr := instance.process, instance.control, instance.stopErr
	host.mu.Unlock()
	if process == nil {
		return stopErr
	}
	return errors.Join(process.Stop(), control.Close())
}

func waitWorkspaceRequests(ctx context.Context, requests []*workspaceRequest) error {
	for _, request := range requests {
		select {
		case <-request.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
