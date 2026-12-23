package notification

import "context"

type chatWake struct {
	conversation string
	wake         chan struct{}
	stop         func() bool
}

// SubscribeWake 为已由调用者授权的会话注册纯正文唤醒；必须先注册再读持久 cursor。
// 例如 c1 的 token 提交只唤醒 c1，不递增任何控制台 topic 水位。
// 返回的 close 必须调用；ctx 取消或 LISTEN 失联也关闭 channel，消费者应重连补读。
func (s *Service) SubscribeWake(ctx context.Context, conversationID string) (<-chan struct{}, func(), error) {
	if s.parent != nil {
		return s.parent.SubscribeWake(ctx, conversationID)
	}
	if conversationID == "" {
		return nil, nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return nil, nil, ErrClosed
	}
	if len(s.chatWakes) >= s.options.MaxSubscriptions {
		return nil, nil, ErrLimit
	}
	wake := &chatWake{conversation: conversationID, wake: make(chan struct{}, 1)}
	s.chatWakes[wake] = struct{}{}
	release := func() { s.mu.Lock(); defer s.mu.Unlock(); s.removeChatWakeLocked(wake) }
	wake.stop = context.AfterFunc(ctx, release)
	return wake.wake, release, nil
}

func (s *Service) removeChatWakeLocked(wake *chatWake) {
	if _, ok := s.chatWakes[wake]; !ok {
		return
	}
	delete(s.chatWakes, wake)
	if wake.stop != nil {
		wake.stop()
	}
	close(wake.wake)
}

func (s *Service) broadcastChatWake(conversation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for wake := range s.chatWakes {
		if conversation != "" && conversation != wake.conversation {
			continue
		}
		select {
		case wake.wake <- struct{}{}:
		default:
		}
	}
}
