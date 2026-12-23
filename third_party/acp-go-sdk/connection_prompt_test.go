package acp

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

type stalledCancelWriter struct {
	calls   atomic.Int32
	first   chan struct{}
	release chan struct{}
}

func (w *stalledCancelWriter) Write(data []byte) (int, error) {
	if w.calls.Add(1) == 1 {
		close(w.first)
	} else {
		<-w.release
	}
	return len(data), nil
}

// 已发出的 Prompt 被取消后必须及时返回，即使远端已不再读取取消通知。
func TestPromptCancellation_DoesNotWaitForCancelWrite(t *testing.T) {
	reader, peer := io.Pipe()
	writer := &stalledCancelWriter{first: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(writer.release); _ = peer.Close(); _ = reader.Close() })
	client := NewClientSideConnection(&clientFuncs{}, writer, reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := client.Prompt(ctx, PromptRequest{SessionId: "session-1", Prompt: []ContentBlock{TextBlock("hello")}})
		finished <- err
	}()
	select {
	case <-writer.first:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt was not written")
	}
	cancel()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("cancelled prompt succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt cancellation waited for a stalled cancel write")
	}
}

func TestPromptCancellation_PreCancelledDoesNotWrite(t *testing.T) {
	reader, peer := io.Pipe()
	writer := &stalledCancelWriter{first: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(writer.release); _ = peer.Close(); _ = reader.Close() })
	client := NewClientSideConnection(&clientFuncs{}, writer, reader)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Prompt(ctx, PromptRequest{SessionId: "session-1"}); err == nil {
		t.Fatal("pre-cancelled prompt succeeded")
	}
	if writer.calls.Load() != 0 {
		t.Fatal("pre-cancelled prompt or session/cancel was written")
	}
}
