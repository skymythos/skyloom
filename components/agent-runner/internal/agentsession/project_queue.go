package agentsession

import (
	"context"
	"path/filepath"
	"sync"
)

// 托管角色共享实际项目目录时按 FIFO 串行执行。键使用最终 cwd，而非
// conversation/member ID，避免两个聊天写同一目录；不同项目互不占槽。
// 这是当前单 Runner 写入权威内的调度锁，不声明能协调外部编辑器或独立 Runner。
var roleProjectQueues = struct {
	sync.Mutex
	byDirectory map[string][]chan struct{}
}{byDirectory: make(map[string][]chan struct{})}

func acquireRoleProject(ctx context.Context, directory string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, err
	}
	waiter := make(chan struct{})
	roleProjectQueues.Lock()
	queue := append(roleProjectQueues.byDirectory[directory], waiter)
	roleProjectQueues.byDirectory[directory] = queue
	if len(queue) == 1 {
		close(waiter)
	}
	roleProjectQueues.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			roleProjectQueues.Lock()
			defer roleProjectQueues.Unlock()
			queue := roleProjectQueues.byDirectory[directory]
			for i, entry := range queue {
				if entry != waiter {
					continue
				}
				queue = append(queue[:i], queue[i+1:]...)
				if len(queue) == 0 {
					delete(roleProjectQueues.byDirectory, directory)
				} else {
					roleProjectQueues.byDirectory[directory] = queue
					if i == 0 {
						close(queue[0])
					}
				}
				return
			}
		})
	}
	select {
	case <-waiter:
		// 已取消的排队项即使刚获交接也不得启动进程。
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}
