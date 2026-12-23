package project

import (
	"context"
	"sync"
)

// ForceReservePurge 在删除身份验证通过后封闭准入，取消目标项目文件请求并等待进程清理。
// 普通 ReservePurge 仍只排空请求，供不允许产生取消副作用的前置检查使用。
func (p *ProjectPurger) ForceReservePurge(ctx context.Context, workspace, project string) (func(), error) {
	if p.Gate == nil {
		return func() {}, ctx.Err()
	}
	return p.Gate.forceReserve(ctx, workspace, project)
}

func (g *ProjectPurgeGate) forceReserve(ctx context.Context, workspace, project string) (func(), error) {
	gate := g.scope(projectPurgeScope{workspace: workspace, project: project})
	if err := gate.forceAdmission.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	gate.mu.Lock()
	gate.forced = true
	requests := make([]*projectFileAdmission, 0, len(gate.requests))
	for request := range gate.requests {
		requests = append(requests, request)
	}
	gate.mu.Unlock()
	releaseForce := sync.OnceFunc(func() {
		gate.mu.Lock()
		gate.forced = false
		gate.mu.Unlock()
		gate.forceAdmission.Release(1)
	})
	for _, request := range requests {
		request.cancel()
	}
	if err := gate.admission.Acquire(ctx, projectPurgeCapacity); err != nil {
		releaseForce()
		return nil, err
	}
	gate.reserved.Store(true)
	return sync.OnceFunc(func() {
		gate.reserved.Store(false)
		gate.admission.Release(projectPurgeCapacity)
		releaseForce()
	}), nil
}
