package agentconversation

import "sync"

// sessionToolHandlerGate 保证关闭后不再接纳调用，并等待问题中断回执写入完成。
type sessionToolHandlerGate struct {
	mu      sync.Mutex
	stopped bool
	active  sync.WaitGroup
}

func (g *sessionToolHandlerGate) begin() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return false
	}
	g.active.Add(1)
	return true
}
func (g *sessionToolHandlerGate) done() { g.active.Done() }
func (g *sessionToolHandlerGate) stop() { g.mu.Lock(); g.stopped = true; g.mu.Unlock() }
func (g *sessionToolHandlerGate) wait() { g.active.Wait() }
