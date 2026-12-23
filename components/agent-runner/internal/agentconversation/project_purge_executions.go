package agentconversation

import (
	"context"
	"sync"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectThreadScope struct{ workspace, project string }
type projectThreadTask struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// projectThreadTasks 让永久删除接管尚在准备或清理目录的 Thread 操作。
// 冻结只作用于目标项目；等待不持有 SQLite 连接或 threadMu，取消后的目录操作先退出再删除。
type projectThreadTasks struct {
	mu      sync.Mutex
	blocked map[projectThreadScope]bool
	active  map[projectThreadScope]map[*projectThreadTask]bool
}

func (g *projectThreadTasks) begin(ctx context.Context, workspace, project string) (context.Context, func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	scope := projectThreadScope{workspace, project}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if g.blocked[scope] {
		return nil, nil, ErrConflict
	}
	ctx, cancel := context.WithCancel(ctx)
	task := &projectThreadTask{cancel: cancel, done: make(chan struct{})}
	if g.active == nil {
		g.active = map[projectThreadScope]map[*projectThreadTask]bool{}
	}
	if g.active[scope] == nil {
		g.active[scope] = map[*projectThreadTask]bool{}
	}
	g.active[scope][task] = true
	return ctx, sync.OnceFunc(func() {
		cancel()
		g.mu.Lock()
		delete(g.active[scope], task)
		if len(g.active[scope]) == 0 {
			delete(g.active, scope)
		}
		close(task.done)
		g.mu.Unlock()
	}), nil
}

func (g *projectThreadTasks) quiesce(ctx context.Context, workspace, project string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	scope := projectThreadScope{workspace, project}
	if g.blocked == nil {
		g.blocked = map[projectThreadScope]bool{}
	}
	g.blocked[scope] = true
	tasks := make([]*projectThreadTask, 0, len(g.active[scope]))
	for task := range g.active[scope] {
		tasks = append(tasks, task)
	}
	g.mu.Unlock()
	release := sync.OnceFunc(func() {
		g.mu.Lock()
		delete(g.blocked, scope)
		g.mu.Unlock()
	})
	for _, task := range tasks {
		task.cancel()
	}
	for _, task := range tasks {
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-task.done:
		}
	}
	return release, nil
}

// WaitProjectPurgeExecutions 在运行时已强制停止后等待 Server 执行封装退出。
// 输入持久意图中的会话范围；成功才允许删除目录，超时保留意图供同一命令续作。
func (s *Store) WaitProjectPurgeExecutions(ctx context.Context, plan ProjectPurgePlan) error {
	if s.waitPurgeExecutions != nil {
		return s.waitPurgeExecutions(ctx, plan)
	}
	return ctx.Err()
}

type projectPurgeWorkers struct{ turns, inputs []string }

func (s *Server) projectPurgeWorkerIDs(ctx context.Context, plan ProjectPurgePlan) (projectPurgeWorkers, error) {
	var ids projectPurgeWorkers
	rows, err := s.store.db.QueryContext(ctx, `SELECT 'turn',t.id FROM turns t JOIN conversations c ON c.id=t.conversation WHERE c.workspace=? AND json_extract(c.document,'$.projectId')=? UNION ALL SELECT 'input',i.id FROM main_inputs i JOIN conversations c ON c.id=i.conversation WHERE c.workspace=? AND json_extract(c.document,'$.projectId')=?`, plan.Project.WorkspaceID, plan.Project.ID, plan.Project.WorkspaceID, plan.Project.ID)
	if err != nil {
		return ids, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, id string
		if err = rows.Scan(&kind, &id); err != nil {
			return ids, err
		}
		if kind == "turn" {
			ids.turns = append(ids.turns, id)
		} else {
			ids.inputs = append(ids.inputs, id)
		}
	}
	return ids, rows.Err()
}

func (s *Server) cancelProjectPurgeExecutions(ctx context.Context, plan ProjectPurgePlan) error {
	ids, err := s.projectPurgeWorkerIDs(ctx, plan)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids.turns {
		if cancel := s.running[id]; cancel != nil {
			cancel()
		}
	}
	for _, id := range ids.inputs {
		if cancel := s.inputWorkerCancels[id]; cancel != nil {
			cancel()
		}
	}
	return nil
}

func (s *Server) waitProjectPurgeExecutions(ctx context.Context, plan ProjectPurgePlan) error {
	ids, err := s.projectPurgeWorkerIDs(ctx, plan)
	if err != nil {
		return err
	}
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = s.ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		running := s.projectPurgeWorkersRunningLocked(ids)
		var exited chan struct{}
		if running {
			exited = s.workerExitedSignalLocked()
		}
		s.mu.Unlock()
		if !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-exited:
		}
	}
}

func (s *Server) projectPurgeWorkersRunningLocked(ids projectPurgeWorkers) bool {
	for _, id := range ids.turns {
		if s.running[id] != nil {
			return true
		}
	}
	for _, id := range ids.inputs {
		if s.inputWorkers[id] {
			return true
		}
	}
	return false
}

func (s *Store) confirmPurgeProject(ctx context.Context, q queryer, command api.Request, input api.ProjectPurgeRequest) (api.Project, error) {
	p, err := s.project(ctx, q, command.WorkspaceID, command.ProjectID, true)
	if err == nil && (!p.Archived || p.Revision != command.ExpectedRevision || p.Name != input.ConfirmName) {
		err = ErrConflict
	}
	return p, err
}
