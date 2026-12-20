package project

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"golang.org/x/sync/semaphore"
)

const projectPurgeCapacity int64 = 1 << 30

type projectPurgeScope struct {
	workspace, project, conversation string
}

type projectPurgeScopeKey struct{}

type projectFileGate struct {
	admission      *semaphore.Weighted
	forceAdmission *semaphore.Weighted
	reserved       atomic.Bool
	mu             sync.Mutex
	forced         bool
	requests       map[*projectFileAdmission]struct{}
}

type projectFileAdmission struct{ cancel context.CancelFunc }

// ProjectPurgeGate 按项目排空文件 HTTP；排队的删除预约优先于晚到读请求，其他项目不受阻。
// 同一项目的所有 Thread 共享准入；未绑定项目的新会话按会话身份隔离。
type ProjectPurgeGate struct {
	mu     sync.Mutex
	scopes map[projectPurgeScope]*projectFileGate
}

func (g *ProjectPurgeGate) scope(scope projectPurgeScope) *projectFileGate {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.scopes == nil {
		g.scopes = map[projectPurgeScope]*projectFileGate{}
	}
	if g.scopes[scope] == nil {
		g.scopes[scope] = &projectFileGate{admission: semaphore.NewWeighted(projectPurgeCapacity), forceAdmission: semaphore.NewWeighted(1), requests: map[*projectFileAdmission]struct{}{}}
	}
	return g.scopes[scope]
}

// Handler 在访问目录前解析权威项目绑定，预约持有到 HTTP 请求及子进程清理结束。
// store 用于把会话和 Thread 归入项目；获取预约后再次检查，拒绝等待期间已被删除的旧绑定。
func (g *ProjectPurgeGate) Handler(next http.Handler, store ConversationProjects) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target, err := projectFileRequest(w, r)
		if err != nil {
			writeEditError(w, err)
			return
		}
		scope, err := projectFileRequestScope(r.Context(), store, target)
		if err != nil {
			writeEditError(w, err)
			return
		}
		ctx, release, err := g.request(r.Context(), scope)
		if err != nil {
			writeEditError(w, err)
			return
		}
		defer release()
		current, err := projectFileRequestScope(ctx, store, target)
		if err != nil {
			writeEditError(w, err)
			return
		}
		if current != scope {
			writeEditError(w, errRepositoryReadConflict)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, projectPurgeScopeKey{}, scope)))
	})
}

func (g *ProjectPurgeGate) read(ctx context.Context, scope projectPurgeScope) (func(), error) {
	gate := g.scope(scope)
	if gate.forcePending() {
		return nil, conversations.ErrConflict
	}
	if err := gate.admission.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	if gate.forcePending() {
		gate.admission.Release(1)
		return nil, conversations.ErrConflict
	}
	return sync.OnceFunc(func() { gate.admission.Release(1) }), nil
}

func (g *ProjectPurgeGate) request(ctx context.Context, scope projectPurgeScope) (context.Context, func(), error) {
	release, err := g.read(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	request := &projectFileAdmission{cancel: cancel}
	gate := g.scope(scope)
	gate.mu.Lock()
	if gate.forced {
		gate.mu.Unlock()
		cancel()
		release()
		return nil, nil, conversations.ErrConflict
	}
	gate.requests[request] = struct{}{}
	gate.mu.Unlock()
	return ctx, sync.OnceFunc(func() {
		gate.mu.Lock()
		delete(gate.requests, request)
		gate.mu.Unlock()
		cancel()
		release()
	}), nil
}

func (gate *projectFileGate) forcePending() bool {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.forced
}

func (g *ProjectPurgeGate) reserve(ctx context.Context, workspace, project string) (func(), error) {
	gate := g.scope(projectPurgeScope{workspace: workspace, project: project})
	if err := gate.admission.Acquire(ctx, projectPurgeCapacity); err != nil {
		return nil, err
	}
	gate.reserved.Store(true)
	return sync.OnceFunc(func() {
		gate.reserved.Store(false)
		gate.admission.Release(projectPurgeCapacity)
	}), nil
}

func (g *ProjectPurgeGate) reserved(workspace, project string) bool {
	return g.scope(projectPurgeScope{workspace: workspace, project: project}).reserved.Load()
}
