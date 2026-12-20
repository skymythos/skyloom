package notification

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Start 同步建立唯一 LISTEN；启动失败不签发通知能力且可重新尝试。
// ctx 取消或 Close 后实例不可重启，应构造新 Service。
func (s *Service) Start(ctx context.Context) error {
	if s.parent != nil {
		return s.parent.Start(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running || s.cancel != nil {
		return ErrClosed
	}
	connection, err := s.connect(ctx)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel, s.running = cancel, true
	go s.run(runCtx, connection)
	return nil
}

func (s *Service) connect(ctx context.Context) (*pgx.Conn, error) {
	config := s.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["application_name"] = "fusion-console-state-listener"
	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := pgx.ConnectConfig(attempt, config)
	if err != nil {
		return nil, fmt.Errorf("notification listen connect: %w", err)
	}
	if _, err = connection.Exec(attempt, "LISTEN fusion_console_state; LISTEN fusion_console_chat"); err != nil {
		closeConnection(ctx, connection)
		return nil, fmt.Errorf("notification LISTEN: %w", err)
	}
	return connection, nil
}

func (s *Service) run(ctx context.Context, connection *pgx.Conn) {
	listenerDone := make(chan struct{})
	go func() { defer close(listenerDone); s.listen(ctx, connection) }()
	ticker := time.NewTicker(s.options.ReconcileInterval)
	access := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	defer access.Stop()
	defer close(s.done)
	for {
		select {
		case <-ctx.Done():
			<-listenerDone
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
			s.failSubscribers(ErrClosed)
			s.followers.Wait()
			return
		case <-s.wake:
			s.refresh(ctx)
		case <-ticker.C:
			s.refresh(ctx)
		case <-access.C:
			s.refresh(ctx)
		}
	}
}

func (s *Service) listen(ctx context.Context, connection *pgx.Conn) {
	defer func() { closeConnection(ctx, connection) }()
	delay := time.Second
	for ctx.Err() == nil {
		notice, err := connection.WaitForNotification(ctx)
		if err == nil {
			if notice.Channel == "fusion_console_chat" {
				s.broadcastChatWake(notice.Payload)
			} else {
				s.signal()
			}
			delay = time.Second
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.failSubscribers(fmt.Errorf("notification listener lost: %w", err))
		closeConnection(ctx, connection)
		connection, delay = s.reconnect(ctx, delay)
		if connection == nil {
			return
		}
		s.signal() // 重连先对账，弥补断线期间无法收到的 NOTIFY。
	}
}

func (s *Service) reconnect(ctx context.Context, delay time.Duration) (*pgx.Conn, time.Duration) {
	for ctx.Err() == nil {
		if !waitRetry(ctx, delay) {
			return nil, delay
		}
		connection, err := s.connect(ctx)
		delay = min(30*time.Second, delay*2)
		if err == nil {
			return connection, delay
		}
	}
	return nil, delay
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func waitRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func closeConnection(parent context.Context, connection *pgx.Conn) {
	if connection == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), time.Second)
	defer cancel()
	_ = connection.Close(ctx) // 清理专用连接不改变已提交业务与持久水位。
}

func replaceUpdate(destination chan Update, update Update) {
	select {
	case <-destination:
	default:
	}
	destination <- update // 所有发送/关闭都在 Service.mu 内，容量始终可用。
}

func sameSnapshot(a, b Snapshot) bool {
	return a.Epoch == b.Epoch && a.ConfigEpoch == b.ConfigEpoch && maps.Equal(a.Versions, b.Versions) && maps.Equal(a.Modes, b.Modes)
}

func cloneSnapshot(value Snapshot) Snapshot {
	value.Versions = maps.Clone(value.Versions)
	value.Modes = maps.Clone(value.Modes)
	value.enabled = maps.Clone(value.enabled)
	value.baseModes = maps.Clone(value.baseModes)
	return value
}

// mergeSnapshots 防止并发的初始化读取和实例批量读取交错时把水位倒退。
// 两次完整向量可以按 topic 取大值；模式只接受不早于已发布共享配置的值。
func mergeSnapshots(current, incoming Snapshot) Snapshot {
	if current.Epoch != incoming.Epoch {
		return incoming
	}
	for topic, version := range current.Versions {
		if greaterDecimal(version, incoming.Versions[topic]) {
			incoming.Versions[topic] = version
		}
	}
	currentConfig, currentScope, _ := strings.Cut(current.ConfigEpoch, ":")
	incomingConfig, incomingScope, _ := strings.Cut(incoming.ConfigEpoch, ":")
	if greaterDecimal(currentConfig, incomingConfig) || currentConfig == incomingConfig && greaterDecimal(currentScope, incomingScope) {
		incoming.ConfigEpoch = current.ConfigEpoch
		incoming.Modes = maps.Clone(current.Modes)
		incoming.enabled = maps.Clone(current.enabled)
		incoming.baseModes = maps.Clone(current.baseModes)
	}
	return incoming
}

func greaterDecimal(a, b string) bool { return len(a) > len(b) || len(a) == len(b) && a > b }
