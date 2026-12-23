package agentconversation

import (
	"context"
	"testing"
	"time"
)

func BenchmarkWaitTurnStopped(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{
		ctx:     ctx,
		cancel:  cancel,
		running: map[string]context.CancelFunc{},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		const turnID = "bench-turn"
		s.mu.Lock()
		s.running[turnID] = func() {}
		s.mu.Unlock()

		go func() {
			time.Sleep(50 * time.Microsecond)
			s.mu.Lock()
			delete(s.running, turnID)
			s.notifyWorkerExitedLocked()
			s.mu.Unlock()
		}()

		if err := s.WaitTurnStopped(ctx, turnID); err != nil {
			b.Fatal(err)
		}
	}
}
