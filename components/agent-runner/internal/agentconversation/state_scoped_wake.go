package agentconversation

import "sync"

type wakeScope struct {
	kind, id string
}

type scopedWake struct {
	ch   chan struct{}
	refs int
}

// stateChangeWake 的全局信号仅用于关闭和底层提交诊断；产品 watch 使用引用计数作用域。
// 暂无订阅的会话不保留内存条目；持久 cursor/版本仍负责恢复漏掉的内存唤醒。
type stateChangeWake struct {
	mu     sync.Mutex
	ch     chan struct{}
	scopes map[wakeScope]*scopedWake
}

func newStateChangeWake() *stateChangeWake {
	return &stateChangeWake{ch: make(chan struct{}), scopes: map[wakeScope]*scopedWake{}}
}

func (w *stateChangeWake) subscribe() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ch
}

func (w *stateChangeWake) subscribeScope(scope wakeScope) (<-chan struct{}, func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry := w.scopes[scope]
	if entry == nil {
		entry = &scopedWake{ch: make(chan struct{})}
		w.scopes[scope] = entry
	}
	entry.refs++
	var once sync.Once
	return entry.ch, func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			entry.refs--
			if entry.refs == 0 {
				delete(w.scopes, scope)
			}
		})
	}
}

func (w *stateChangeWake) signalScopes(scopes []wakeScope) {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.ch)
	w.ch = make(chan struct{})
	for _, scope := range scopes {
		if entry := w.scopes[scope]; entry != nil {
			close(entry.ch)
			entry.ch = make(chan struct{})
		}
	}
}

func (w *stateChangeWake) signal() {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.ch)
	w.ch = make(chan struct{})
	for _, entry := range w.scopes {
		close(entry.ch)
		entry.ch = make(chan struct{})
	}
}
