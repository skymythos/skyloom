package imgateway

import (
	"context"
	"time"
)

type OutboxSender interface {
	SendOutbox(context.Context, Outbox) error
}

type DeliveryWorker struct {
	repository       DeliveryStore
	sender           OutboxSender
	workerID         string
	interval         time.Duration
	done             chan struct{}
	provider, tenant string
}

type channelOutboxClaimer interface {
	ClaimChannelOutbox(context.Context, string, time.Time, time.Duration, int, string, string) ([]Outbox, error)
}

// SetChannelScope 把投递租约限定到当前应用的 Provider/Tenant，防止另一个 Bot 抢走消息。
func (worker *DeliveryWorker) SetChannelScope(provider, tenant string) error {
	if provider == "" || tenant == "" {
		return ErrInvalid
	}
	if _, ok := worker.repository.(channelOutboxClaimer); !ok {
		return ErrInvalid
	}
	worker.provider, worker.tenant = provider, tenant
	return nil
}

func NewDeliveryWorker(repository DeliveryStore, sender OutboxSender, workerID string, interval time.Duration) (*DeliveryWorker, error) {
	if repository == nil || sender == nil || workerID == "" || interval <= 0 {
		return nil, ErrInvalid
	}
	return &DeliveryWorker{repository: repository, sender: sender, workerID: workerID, interval: interval, done: make(chan struct{})}, nil
}

func (worker *DeliveryWorker) Start(ctx context.Context) {
	go func() {
		defer close(worker.done)
		ticker := time.NewTicker(worker.interval)
		defer ticker.Stop()
		for {
			worker.RunOnce(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (worker *DeliveryWorker) Close() { <-worker.done }

// RunOnce 投递当前可领取的批次，失败沿用原消息租约安排重试。
func (worker *DeliveryWorker) RunOnce(ctx context.Context) {
	now := time.Now().UTC()
	var items []Outbox
	var err error
	if worker.provider != "" {
		items, err = worker.repository.(channelOutboxClaimer).ClaimChannelOutbox(ctx, worker.workerID, now, time.Minute, 20, worker.provider, worker.tenant)
	} else {
		items, err = worker.repository.ClaimOutbox(ctx, worker.workerID, now, time.Minute, 20)
	}
	if err != nil {
		return
	}
	for _, item := range items {
		if err = worker.sender.SendOutbox(ctx, item); err == nil {
			_ = worker.repository.MarkOutboxDelivered(ctx, item.ID, worker.workerID, item.LeaseToken, time.Now().UTC())
			continue
		}
		retry := time.Now().UTC().Add(time.Duration(item.Attempts*item.Attempts) * time.Second)
		// last_error is operator-visible (Console, logs, support exports), so the
		// provider's own text never lands there raw: it may embed the request URL
		// or a tenant access token.
		_ = worker.repository.RetryOutbox(ctx, item.ID, worker.workerID, item.LeaseToken, retry, "delivery failed: "+SanitizeChannelError(err), 8)
	}
}

// DeliveryStore 是宿主持久发件箱的窄端口。平台可以在原业务事务内写入发件箱；
// 网关只领取、投递及确认，不要求拆表、拆库或增加一次跨进程提交。
type DeliveryStore interface {
	ClaimOutbox(context.Context, string, time.Time, time.Duration, int) ([]Outbox, error)
	MarkOutboxDelivered(context.Context, string, string, string, time.Time) error
	RetryOutbox(context.Context, string, string, string, time.Time, string, int) error
}
