package notification

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type subscriber struct {
	scope   Scope
	updates chan Update
	last    Snapshot
	stop    func() bool
	done    chan struct{}
	err     error
}

type followedScope struct {
	cancel     context.CancelFunc
	refs       int
	modes      map[string]string
	revision   uint64
	ready      chan struct{}
	negotiated bool
}

// Service 每实例拥有一个 LISTEN 连接和有界订阅表，连接丢失会显式终止订阅。
// NOTIFY 只是唤醒；完整版本从权威 PG 批量读取，漏通知由实例定时对账恢复。
type Service struct {
	pool          *pgxpool.Pool
	options       Options
	mu            sync.Mutex
	subscriptions map[*subscriber]struct{}
	wake          chan struct{}
	cancel        context.CancelFunc
	done          chan struct{}
	running       bool
	following     map[Scope]*followedScope
	followers     sync.WaitGroup
	chatWakes     map[*chatWake]struct{}
	parent        *Service
	lease         *followedScope
}

// NewService 只校验依赖和预算，不建立连接；例如 nil pool 返回 ErrInvalid。
func NewService(pool *pgxpool.Pool, options Options) (*Service, error) {
	if pool == nil || options.MaxSubscriptions < 0 || options.ReconcileInterval < 0 {
		return nil, ErrInvalid
	}
	if options.MaxSubscriptions == 0 {
		options.MaxSubscriptions = 1024
	}
	if options.ReconcileInterval == 0 {
		options.ReconcileInterval = 30 * time.Second
	}
	return &Service{pool: pool, options: options, subscriptions: make(map[*subscriber]struct{}), following: make(map[Scope]*followedScope), chatWakes: make(map[*chatWake]struct{}), wake: make(chan struct{}, 1), done: make(chan struct{})}, nil
}

// ReadSnapshot 读取指定当前身份及 Workspace 的水位；已撤权返回 ErrForbidden。
// 例如 user A 读 w1 只得到 A/w1、A 和共享范围，永不返回 user B 的版本。
func (s *Service) ReadSnapshot(ctx context.Context, scope Scope) (Snapshot, error) {
	if s.parent != nil {
		return s.parent.ReadSnapshot(ctx, scope)
	}
	if scope.UserID == "" || scope.WorkspaceID == "" {
		return Snapshot{}, ErrInvalid
	}
	values, err := readScopes(ctx, s.pool, []Scope{scope})
	if err != nil {
		return Snapshot{}, err
	}
	update := values[scope]
	s.mu.Lock()
	update.Snapshot = s.applyScopeModes(scope, update.Snapshot)
	s.mu.Unlock()
	return update.Snapshot, update.Err
}

// Subscribe 先注册后取快照；读取期间的唤醒仍留在容量 1 的 Updates 中。
// 成功返回后调用方必须 Close；取消 ctx、撤权、依赖故障和实例退出也会释放预算。
func (s *Service) Subscribe(ctx context.Context, scope Scope) (*Subscription, error) {
	if s.parent != nil {
		return s.parent.Subscribe(ctx, scope)
	}
	if scope.UserID == "" || scope.WorkspaceID == "" {
		return nil, ErrInvalid
	}
	sub, ready, err := s.registerSubscription(ctx, scope)
	if err != nil {
		return nil, err
	}
	if err = s.waitNegotiation(ctx, sub, ready); err != nil {
		s.remove(sub, nil)
		return nil, err
	}
	snapshot, err := s.ReadSnapshot(ctx, scope)
	if err != nil {
		s.remove(sub, nil)
		return nil, err
	}
	snapshot, err = s.initializeSubscription(sub, snapshot)
	if err != nil {
		s.remove(sub, nil)
		return nil, err
	}
	return &Subscription{Initial: snapshot, Updates: sub.updates, close: func() { s.remove(sub, nil) }}, nil
}

func (s *Service) remove(sub *subscriber, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeLocked(sub, err)
}

func (s *Service) removeLocked(sub *subscriber, err error) {
	if _, ok := s.subscriptions[sub]; !ok {
		return
	}
	delete(s.subscriptions, sub)
	sub.err = err
	close(sub.done)
	s.stopFollowLocked(sub.scope)
	if sub.stop != nil {
		sub.stop()
	}
	if err != nil {
		replaceUpdate(sub.updates, Update{Err: err})
	}
	close(sub.updates)
}

// ActiveScopes 返回去重后的范围快照，供共享外部观察器按 scope 管理生命周期。
// 列表是瞬时副本；调用方不得把其中的身份当作后续授权凭据。
func (s *Service) ActiveScopes() []Scope {
	if s.parent != nil {
		return s.parent.ActiveScopes()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	scopes := make(map[Scope]struct{})
	for sub := range s.subscriptions {
		scopes[sub.scope] = struct{}{}
	}
	values := make([]Scope, 0, len(scopes))
	for scope := range scopes {
		values = append(values, scope)
	}
	return values
}

func (s *Service) refresh(ctx context.Context) {
	scopes := s.ActiveScopes()
	if len(scopes) == 0 {
		return
	}
	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	values, err := readScopes(attempt, s.pool, scopes)
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range s.subscriptions {
		if err != nil {
			s.removeLocked(sub, err)
			continue
		}
		update, ok := values[sub.scope]
		if !ok {
			continue
		} // 在查询之后新建的订阅由自己的 Initial 覆盖。
		if update.Err != nil {
			s.removeLocked(sub, update.Err)
			continue
		}
		update.Snapshot = s.applyScopeModes(sub.scope, update.Snapshot)
		update.Snapshot = mergeSnapshots(sub.last, update.Snapshot)
		if sameSnapshot(sub.last, update.Snapshot) {
			continue
		}
		sub.last = cloneSnapshot(update.Snapshot)
		replaceUpdate(sub.updates, Update{Snapshot: cloneSnapshot(update.Snapshot)})
	}
}

func (s *Service) failSubscribers(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range s.subscriptions {
		s.removeLocked(sub, err)
	}
	for wake := range s.chatWakes {
		s.removeChatWakeLocked(wake)
	}
}

// Close 取消监听和对账，等待专用连接释放，再返回；可重复调用。
// 必须先 Close Service 再 Close pool，避免后台操作与依赖销毁交错。
func (s *Service) Close() {
	if s.parent != nil {
		s.parent.Close()
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-s.done
	}
}
