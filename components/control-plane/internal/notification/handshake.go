package notification

import "context"

func (s *Service) registerSubscription(ctx context.Context, scope Scope) (*subscriber, <-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return nil, nil, ErrClosed
	}
	if len(s.subscriptions) >= s.options.MaxSubscriptions {
		return nil, nil, ErrLimit
	}
	sub := &subscriber{scope: scope, updates: make(chan Update, 1), done: make(chan struct{})}
	s.subscriptions[sub] = struct{}{}
	ready := s.startFollowLocked(ctx, scope)
	sub.stop = context.AfterFunc(ctx, func() { s.remove(sub, nil) })
	return sub, ready, nil
}

// 首订阅等外部 baseline 的首次能力决定，避免每次健康轮换先 legacy 后 notification 导致无变化补拉。
// 提前返回的 Follow 也会完成协商并维持 legacy；取消、撤权和实例停止必须唤醒这个等待。
func (s *Service) waitNegotiation(ctx context.Context, sub *subscriber, ready <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-sub.done:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if sub.err != nil {
			return sub.err
		}
		return ErrClosed
	case <-ready:
		return nil
	}
}

// Initial 覆盖此前已排队的普通完整向量，初始化完成后不再回放旧 legacy。
// 错误不是普通快照，必须保留其终止语义；latest mode 在同锁内应用，避免快照 I/O 与 mode 更新交错。
func (s *Service) initializeSubscription(sub *subscriber, snapshot Snapshot) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subscriptions[sub]; !ok {
		if sub.err != nil {
			return Snapshot{}, sub.err
		}
		return Snapshot{}, ErrClosed
	}
	snapshot = s.applyScopeModes(sub.scope, mergeSnapshots(sub.last, snapshot))
	select {
	case queued := <-sub.updates:
		if queued.Err != nil {
			return Snapshot{}, queued.Err
		}
	default:
	}
	sub.last = cloneSnapshot(snapshot)
	return snapshot, nil
}

func (s *Service) finishFollow(scope Scope, follow *followedScope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.following[scope] == follow {
		s.completeNegotiationLocked(follow)
	}
}

func (s *Service) completeNegotiationLocked(follow *followedScope) {
	if !follow.negotiated {
		follow.negotiated = true
		close(follow.ready)
	}
}
