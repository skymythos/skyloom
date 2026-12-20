package interaction

import (
	"context"
	"testing"
	"time"
)

type blockingProcessor struct{ calls chan struct{} }

func (p blockingProcessor) ProcessOne(ctx context.Context) (bool, error) {
	p.calls <- struct{}{}
	<-ctx.Done()
	return false, ctx.Err()
}

type blockingScanner struct{ calls chan struct{} }

func (s blockingScanner) ScanPage(ctx context.Context, _ string, limit int) (string, error) {
	if limit != 10 {
		panic("unbounded scan")
	}
	s.calls <- struct{}{}
	<-ctx.Done()
	return "", ctx.Err()
}
func TestRuntimeIsolatesScannerAndStopsAllWorkers(t *testing.T) {
	operations := make(chan struct{}, 4)
	scans := make(chan struct{}, 1)
	stop := (Runtime{Operations: blockingProcessor{operations}, Scanner: blockingScanner{scans}}).Start(context.Background())
	defer stop()
	for range 4 {
		select {
		case <-operations:
		case <-time.After(time.Second):
			t.Fatal("operations blocked by scanner")
		}
	}
	select {
	case <-scans:
	case <-time.After(time.Second):
		t.Fatal("scanner not started")
	}
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("workers did not stop")
	}
}
