package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const nativeBatchBytes = 4 << 20

type nativeDelivery struct {
	event   native.Event
	bytes   int
	barrier chan error
}

// nativeEventWriter 只缓冲尚未确认的原生通知；终态返回前必须等待整批提交。
// 上游返回即关闭并等待写入器，不能把内存入队当作用户消息的持久受理。
type nativeEventWriter struct {
	ctx    context.Context
	queue  chan nativeDelivery
	done   chan struct{}
	failed chan struct{}
	sendMu sync.Mutex
	errMu  sync.Mutex
	closed bool
	err    error
	commit func([]native.Event) error
}

func newNativeEventWriter(ctx context.Context, commit func([]native.Event) error) *nativeEventWriter {
	w := &nativeEventWriter{ctx: ctx, queue: make(chan nativeDelivery, 128), done: make(chan struct{}), failed: make(chan struct{}), commit: commit}
	go safego.Run("agentconversation.native_event_writer", w.run)
	return w
}

func (w *nativeEventWriter) emit(event native.Event) error {
	raw := encode(event)
	if len(raw) > 256<<10 {
		return ErrInvalid
	}
	var frozen native.Event
	if err := json.Unmarshal(raw, &frozen); err != nil {
		return err
	}
	delivery := nativeDelivery{event: frozen, bytes: len(raw)}
	if nativeBarrier(event.Kind) {
		delivery.barrier = make(chan error, 1)
	}
	if err := w.enqueue(delivery); err != nil {
		return err
	}
	if delivery.barrier == nil {
		return nil
	}
	select {
	case err := <-delivery.barrier:
		return err
	case <-w.failed:
		return w.failure()
	}
}

func (w *nativeEventWriter) enqueue(delivery nativeDelivery) error {
	w.sendMu.Lock()
	defer w.sendMu.Unlock()
	if w.closed {
		return errors.New("native event writer closed")
	}
	if err := w.failure(); err != nil {
		return err
	}
	if err := w.ctx.Err(); err != nil {
		return err
	}
	select {
	case <-w.failed:
		return w.failure()
	case <-w.ctx.Done():
		return w.ctx.Err()
	case w.queue <- delivery:
		return nil
	}
}

func nativeBarrier(kind string) bool {
	return kind == "completed" || kind == "failed" || kind == "permission" || kind == "permission_resolved" || kind == "input" || kind == "session" || kind == "native_pass"
}

func (w *nativeEventWriter) close() error {
	w.sendMu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.sendMu.Unlock()
	<-w.done
	return w.failure()
}

func (w *nativeEventWriter) failure() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return w.err
}

func (w *nativeEventWriter) run() {
	defer close(w.done)
	for first := range w.queue {
		batch, closed := w.collect(first)
		events := make([]native.Event, len(batch))
		for i, item := range batch {
			events[i] = item.event
		}
		err := w.commit(events)
		if err != nil {
			w.errMu.Lock()
			w.err = err
			w.errMu.Unlock()
			close(w.failed)
		}
		for _, item := range batch {
			if item.barrier != nil {
				item.barrier <- err
			}
		}
		if err != nil || closed {
			return
		}
	}
}

func (w *nativeEventWriter) collect(first nativeDelivery) ([]nativeDelivery, bool) {
	batch := []nativeDelivery{first}
	size := first.bytes
	timer := time.NewTimer(5 * time.Millisecond)
	defer timer.Stop()
	for len(batch) < 256 && size < nativeBatchBytes && batch[len(batch)-1].barrier == nil {
		select {
		case item, ok := <-w.queue:
			if !ok {
				return batch, true
			}
			batch = append(batch, item)
			size += item.bytes
		case <-timer.C:
			return batch, false
		}
	}
	return batch, false
}
