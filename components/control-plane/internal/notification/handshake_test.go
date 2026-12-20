package notification

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type subscribeResult struct {
	sub *Subscription
	err error
}

func subscribeAsync(service *Service, ctx context.Context) <-chan subscribeResult {
	result := make(chan subscribeResult, 1)
	go func() { sub, err := service.Subscribe(ctx, scopeA); result <- subscribeResult{sub: sub, err: err} }()
	return result
}

func receiveSubscription(t *testing.T, result <-chan subscribeResult) subscribeResult {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("subscription handshake hung")
		return subscribeResult{}
	}
}

// 真实 PG + 延迟外部基线：每次健康轮换都必须先协商，再发 Initial。
// 等待期间强制排入 legacy 对账帧；新 Initial 覆盖它，不能回放成 mode 降级再升级触发空闲 Pull。
func TestSubscriptionWaitsForNegotiationAcrossHealthyRotation(t *testing.T) {
	pool := notificationPool(t)
	entered := make(chan chan struct{}, 1)
	exited := make(chan struct{}, 1)
	service := serviceFor(t, pool, Options{FollowScope: func(ctx context.Context, scope Scope, service *Service) {
		defer func() { exited <- struct{}{} }()
		gate := make(chan struct{})
		entered <- gate
		select {
		case <-gate:
		case <-ctx.Done():
			return
		}
		if service.Observe(ctx, scope, "chat.projects", "stable-source:4") != nil {
			return
		}
		if service.SetScopeModes(scope, map[string]string{"chat.projects": "notification"}) != nil {
			return
		}
		<-ctx.Done()
	}})
	var previous Snapshot
	for rotation := range 3 {
		result := subscribeAsync(service, t.Context())
		gate := <-entered
		service.refresh(t.Context()) // 将 baseline 前的旧 legacy 向量放入真实订阅缓冲。
		select {
		case value := <-result:
			t.Fatalf("Initial escaped before baseline: %+v", value)
		case <-time.After(30 * time.Millisecond):
		}
		close(gate)
		value := receiveSubscription(t, result)
		if value.err != nil {
			t.Fatal(value.err)
		}
		if value.sub.Initial.Modes["chat.projects"] != "notification" {
			t.Fatal(value.sub.Initial)
		}
		if rotation > 0 && !sameSnapshot(previous, value.sub.Initial) {
			t.Fatalf("healthy rotation changed vector: before=%+v after=%+v", previous, value.sub.Initial)
		}
		previous = value.sub.Initial
		service.refresh(t.Context())
		select {
		case update := <-value.sub.Updates:
			if update.Err != nil || update.Snapshot.Modes["chat.projects"] != "notification" {
				t.Fatalf("stale legacy replayed after negotiated Initial: %+v", update)
			}
		default:
		}
		value.sub.Close()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			t.Fatal("follower not canceled")
		}
	}
}

// Follow 在首次 SetScopeModes 前返回时，初始化应明确采用 legacy，而不是无限等待。
func TestSubscriptionFollowerEarlyReturnCompletesLegacyNegotiation(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{FollowScope: func(context.Context, Scope, *Service) {}})
	value := receiveSubscription(t, subscribeAsync(service, t.Context()))
	if value.err != nil {
		t.Fatal(value.err)
	}
	defer value.sub.Close()
	if value.sub.Initial.Modes["chat.projects"] != "legacy" {
		t.Fatal(value.sub.Initial)
	}
}

// 握手尚未完成时取消请求、依赖撤权和实例停止都必须唤醒等待并回收后台观察器。
func TestSubscriptionPendingNegotiationCancellationAndShutdown(t *testing.T) {
	for _, reason := range []string{"request", "revocation", "shutdown"} {
		t.Run(reason, func(t *testing.T) {
			pool := notificationPool(t)
			entered := make(chan struct{})
			exited := make(chan struct{})
			service := serviceFor(t, pool, Options{FollowScope: func(ctx context.Context, _ Scope, _ *Service) { close(entered); <-ctx.Done(); close(exited) }})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := subscribeAsync(service, ctx)
			<-entered
			want := ErrClosed
			switch reason {
			case "request":
				cancel()
				want = context.Canceled
			case "revocation":
				execSQL(t, pool, `DELETE FROM workspace_memberships WHERE user_id=$1`, userA)
				service.refresh(t.Context())
				want = ErrForbidden
			case "shutdown":
				service.Close()
			}
			value := receiveSubscription(t, result)
			if !errors.Is(value.err, want) {
				t.Fatalf("got=%v want=%v", value.err, want)
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("pending follower leaked")
			}
		})
	}
}

// scope 覆盖被撤销后必须恢复 PG 基础模式；不能在重新应用最新覆盖时沿用旧 notification。
func TestScopeModeRemovalRestoresBaseMode(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	sub, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err = service.SetScopeModes(scopeA, map[string]string{"chat.projects": "notification"}); err != nil {
		t.Fatal(err)
	}
	current := readSnapshot(t, service, scopeA)
	if current.Modes["chat.projects"] != "notification" {
		t.Fatal(current)
	}
	if err = service.SetScopeModes(scopeA, nil); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	current = service.applyScopeModes(scopeA, current)
	service.mu.Unlock()
	if current.Modes["chat.projects"] != "legacy" {
		t.Fatal(current)
	}
}

// 旧 Follow 在取消后的错误分支晚到时，不能替新 Follow 宣告 legacy 或提前关闭其握手屏障。
func TestOldFollowerCannotNegotiateNewScopeGeneration(t *testing.T) {
	pool := notificationPool(t)
	var calls atomic.Int32
	oldRelease := make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(oldRelease) })
	defer releaseOld()
	oldResult := make(chan error, 1)
	newStarted := make(chan struct{})
	newBaseline := make(chan struct{})
	service := serviceFor(t, pool, Options{FollowScope: func(ctx context.Context, scope Scope, handle *Service) {
		if calls.Add(1) == 1 {
			if handle.Observe(ctx, scope, "chat.projects", "same-source:1") != nil {
				return
			}
			if handle.SetScopeModes(scope, map[string]string{"chat.projects": "notification"}) != nil {
				return
			}
			<-ctx.Done()
			<-oldRelease
			oldResult <- handle.SetScopeModes(scope, map[string]string{"chat.projects": "legacy"})
			return
		}
		close(newStarted)
		select {
		case <-newBaseline:
		case <-ctx.Done():
			return
		}
		if handle.Observe(ctx, scope, "chat.projects", "same-source:1") != nil {
			return
		}
		if handle.SetScopeModes(scope, map[string]string{"chat.projects": "notification"}) != nil {
			return
		}
		<-ctx.Done()
	}})
	first := receiveSubscription(t, subscribeAsync(service, t.Context()))
	if first.err != nil {
		t.Fatal(first.err)
	}
	first.sub.Close()
	next := subscribeAsync(service, t.Context())
	<-newStarted
	releaseOld()
	if err := <-oldResult; !errors.Is(err, ErrClosed) {
		t.Fatalf("old generation changed new modes: %v", err)
	}
	select {
	case value := <-next:
		t.Fatalf("old follower completed new handshake: %+v", value)
	case <-time.After(30 * time.Millisecond):
	}
	close(newBaseline)
	second := receiveSubscription(t, next)
	if second.err != nil {
		t.Fatal(second.err)
	}
	defer second.sub.Close()
	if second.sub.Initial.Modes["chat.projects"] != "notification" || !maps.Equal(first.sub.Initial.Versions, second.sub.Initial.Versions) {
		t.Fatal(second.sub.Initial)
	}
}
