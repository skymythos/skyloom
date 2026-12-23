package notification

import (
	"context"
	"fmt"
	"maps"
	"strings"
)

// Observe 原子接收外部权威显示快照的摘要；相同摘要不递增版本。
// 例如 baseline e1:4 首次变更水位，重复 e1:4 无副作用，重建 e2:0 会失效。
// digest 必须是不含凭据的摘要；这不是业务提交后的双写补偿，业务表仍使用事务 trigger。
func (s *Service) Observe(ctx context.Context, scope Scope, topic, digest string) error {
	if s.parent != nil {
		return s.parent.Observe(ctx, scope, topic, digest)
	}
	if digest == "" || len(digest) > 512 {
		return ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var kind string
	if err = tx.QueryRow(ctx, `SELECT scope_kind FROM console_state_topics WHERE topic=$1`, topic).Scan(&kind); err != nil {
		return err
	}
	if !validTopicScope(kind, scope) {
		return ErrInvalid
	}
	tag, err := tx.Exec(ctx, `INSERT INTO console_state_observations(topic,user_id,workspace_id,digest) VALUES($1,$2,$3,$4)
	ON CONFLICT(topic,user_id,workspace_id) DO UPDATE SET digest=EXCLUDED.digest
	WHERE console_state_observations.digest IS DISTINCT FROM EXCLUDED.digest`, topic, scope.UserID, scope.WorkspaceID, digest)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		if err = MarkChanged(ctx, tx, topic, scope); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SetScopeModes 更新单一活跃范围的外部生产者能力，并唤醒完整 PG 快照读取。
// 调用前必须完成该 scope 全部基线 Observe；来源失联时立刻设 legacy。
// scope 无订阅时返回 ErrClosed；新订阅必须重新完成来源基线，不能继承旧能力。
func (s *Service) SetScopeModes(scope Scope, modes map[string]string) error {
	if s.parent != nil {
		return s.parent.setScopeModes(scope, modes, s.lease)
	}
	return s.setScopeModes(scope, modes, nil)
}

func (s *Service) setScopeModes(scope Scope, modes map[string]string, lease *followedScope) error {
	for topic, mode := range modes {
		if !knownTopic(topic) || mode != "legacy" && mode != "notification" {
			return ErrInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	follow := s.following[scope]
	if follow == nil || lease != nil && follow != lease {
		return ErrClosed
	}
	s.completeNegotiationLocked(follow)
	if maps.Equal(follow.modes, modes) {
		return nil
	}
	follow.modes = maps.Clone(modes)
	follow.revision++
	s.signal()
	return nil
}

func knownTopic(topic string) bool {
	switch topic {
	case "environment.personal", "chat.projects", "chat.conversations", "chat.threads", "chat.roles", "tasks.summary", "serverless.functions":
		return true
	default:
		return false
	}
}

func (s *Service) startFollowLocked(parent context.Context, scope Scope) <-chan struct{} {
	if follow := s.following[scope]; follow != nil {
		follow.refs++
		return follow.ready
	}
	// watcher 属于整个 scope；首条 HTTP 请求结束后，其他订阅仍需继续跟随。
	// 最后订阅取消和实例 shutdown 都通过 stopFollowLocked 显式取消它。
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	follow := &followedScope{cancel: cancel, refs: 1, ready: make(chan struct{})}
	s.following[scope] = follow
	if s.options.FollowScope != nil {
		// 旧 watcher 取消后的错误分支可能晚于新 watcher 启动；handle 固定代次，
		// 防止旧 legacy 决定提前完成新握手或撤销新模式，其余能力仍转发到同一实例。
		handle := &Service{pool: s.pool, parent: s, lease: follow}
		s.followers.Go(func() { defer s.finishFollow(scope, follow); s.options.FollowScope(ctx, scope, handle) })
	} else {
		s.completeNegotiationLocked(follow)
	}
	return follow.ready
}

func (s *Service) stopFollowLocked(scope Scope) {
	follow := s.following[scope]
	if follow == nil {
		return
	}
	follow.refs--
	if follow.refs == 0 {
		follow.cancel()
		delete(s.following, scope)
	}
}

func (s *Service) applyScopeModes(scope Scope, snapshot Snapshot) Snapshot {
	if snapshot.baseModes != nil {
		snapshot.Modes = maps.Clone(snapshot.baseModes)
	}
	snapshot.ConfigEpoch, _, _ = strings.Cut(snapshot.ConfigEpoch, ":")
	if follow := s.following[scope]; follow != nil && follow.revision > 0 {
		snapshot.Modes = maps.Clone(snapshot.Modes)
		for topic, mode := range follow.modes {
			if snapshot.enabled[topic] {
				snapshot.Modes[topic] = mode
			}
		}
		snapshot.ConfigEpoch = fmt.Sprintf("%s:%d", snapshot.ConfigEpoch, follow.revision)
	}
	return snapshot
}

// SetTopicEnabled 原子修改所有实例共享的发布开关；撤销优先于 scope 动态能力。
// 例如 functions=false 提交后每个实例立即收到 NOTIFY，新连接与现有连接都退回 legacy。
// 回滚必须先撤销并等待客户端模式租约到期，再停止生产者。
func (s *Service) SetTopicEnabled(ctx context.Context, topic string, enabled bool) error {
	if s.parent != nil {
		return s.parent.SetTopicEnabled(ctx, topic, enabled)
	}
	if !knownTopic(topic) {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE console_state_topics SET enabled=$2 WHERE topic=$1`, topic, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalid
	}
	return nil
}
