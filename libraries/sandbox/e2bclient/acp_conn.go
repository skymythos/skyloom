package e2bclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// ACPStdioConn adapts a remote envd process (stdout/stderr + SendProcessInput)
// into a standard io.ReadWriteCloser usable by upstream ACP stdio clients.
type ACPStdioConn struct {
	client      *Client
	target      EnvdTarget
	selector    ProcessSelector
	stream      *ProcessStream
	writeCtx    context.Context
	writeCancel context.CancelFunc

	pr *io.PipeReader
	pw *io.PipeWriter

	stderrMu sync.Mutex
	stderr   []byte

	pidMu sync.RWMutex
	pid   uint32

	endMu   sync.RWMutex
	endEvt  *ProcessEndEvent
	pumpErr error

	closeOnce sync.Once
	stopAfter func() bool
	doneCh    chan struct{}
}

// OpenACPStdioConn starts a remote ACP command in the sandbox and wraps its stdio as an io.ReadWriteCloser.
// Callers may invoke PID() once the process start event arrives, and Wait() for exit status after Close or EOF.
func (c *Client) OpenACPStdioConn(ctx context.Context, target EnvdTarget, req StartProcessRequest) (*ACPStdioConn, error) {
	stream, err := c.StartProcess(ctx, target, req)
	if err != nil {
		return nil, err
	}
	return newACPStdioConn(ctx, c, target, ProcessSelector{Tag: req.Tag}, stream), nil
}

// ReconnectACPStdioConn attaches to an already-running remote process and resumes its stdio stream.
func (c *Client) ReconnectACPStdioConn(ctx context.Context, target EnvdTarget, selector ProcessSelector) (*ACPStdioConn, error) {
	stream, err := c.ConnectProcess(ctx, target, selector)
	if err != nil {
		return nil, err
	}
	return newACPStdioConn(ctx, c, target, selector, stream), nil
}

func newACPStdioConn(ctx context.Context, client *Client, target EnvdTarget, selector ProcessSelector, stream *ProcessStream) *ACPStdioConn {
	pr, pw := io.Pipe()
	writeCtx, writeCancel := context.WithCancel(ctx)
	conn := &ACPStdioConn{
		client:      client,
		target:      target,
		selector:    selector,
		stream:      stream,
		writeCtx:    writeCtx,
		writeCancel: writeCancel,
		pr:          pr,
		pw:          pw,
		doneCh:      make(chan struct{}),
	}
	conn.stopAfter = context.AfterFunc(writeCtx, func() {
		if err := writeCtx.Err(); err != nil {
			_ = conn.pw.CloseWithError(err)
		} else {
			_ = conn.pw.Close()
		}
		conn.stream.Close()
	})
	go conn.pump()
	return conn
}

// Read returns bytes emitted by the remote process stdout.
func (a *ACPStdioConn) Read(p []byte) (int, error) {
	return a.pr.Read(p)
}

// Write forwards bytes to the remote process stdin via envd SendProcessInput.
func (a *ACPStdioConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := a.sendInputWithStartupRetry(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (a *ACPStdioConn) sendInputWithStartupRetry(p []byte) error {
	backoffs := []time.Duration{
		15 * time.Millisecond,
		30 * time.Millisecond,
		60 * time.Millisecond,
		120 * time.Millisecond,
		250 * time.Millisecond,
		500 * time.Millisecond,
		time.Second,
	}
	for attempt := 0; ; attempt++ {
		err := a.client.SendProcessInput(a.writeCtx, a.target, a.currentSelector(), p)
		if err == nil {
			return nil
		}
		if !a.shouldRetryStartupNotFound(err, attempt, len(backoffs)) {
			return a.terminalWriteError(err)
		}
		if waitErr := a.waitRetryDelay(backoffs[attempt], err); waitErr != nil {
			return a.terminalWriteError(waitErr)
		}
	}
}

func (a *ACPStdioConn) terminalWriteError(fallback error) error {
	select {
	case <-a.doneCh:
	default:
		return fallback
	}
	a.endMu.RLock()
	pumpErr := a.pumpErr
	endEvt := a.endEvt
	a.endMu.RUnlock()
	if pumpErr != nil {
		return pumpErr
	}
	if endEvt != nil && endEvt.ExitCode != 0 {
		return fmt.Errorf("remote process exited with code %d before accepting input: %w", endEvt.ExitCode, fallback)
	}
	return fallback
}

func (a *ACPStdioConn) shouldRetryStartupNotFound(err error, attempt, maxRetries int) bool {
	if a.selector.PID != 0 || attempt >= maxRetries || !errors.Is(err, ErrNotFound) {
		return false
	}
	select {
	case <-a.doneCh:
		return false
	default:
		return true
	}
}

func (a *ACPStdioConn) waitRetryDelay(d time.Duration, lastErr error) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-a.writeCtx.Done():
		return a.writeCtx.Err()
	case <-a.doneCh:
		return lastErr
	case <-timer.C:
		return nil
	}
}

// Close closes the underlying envd stream and stdout pipe.
func (a *ACPStdioConn) Close() error {
	var err error
	a.closeOnce.Do(func() {
		a.writeCancel()
		err = errors.Join(a.pw.Close(), a.pr.Close())
		a.stream.Close()
		<-a.doneCh
	})
	return err
}

// PID returns the remote process PID once reported by envd, or 0 if not yet received.
func (a *ACPStdioConn) PID() uint32 {
	a.pidMu.RLock()
	defer a.pidMu.RUnlock()
	return a.pid
}

// Wait blocks until the remote stream finishes and returns its end event and terminal error.
func (a *ACPStdioConn) Wait() (*ProcessEndEvent, error) {
	<-a.doneCh
	a.endMu.RLock()
	defer a.endMu.RUnlock()
	return a.endEvt, a.pumpErr
}

// Stderr returns buffered stderr captured from the remote process stream.
func (a *ACPStdioConn) Stderr() []byte {
	a.stderrMu.Lock()
	defer a.stderrMu.Unlock()
	out := make([]byte, len(a.stderr))
	copy(out, a.stderr)
	return out
}

func (a *ACPStdioConn) currentSelector() ProcessSelector {
	if a.selector.PID != 0 {
		return ProcessSelector{PID: a.selector.PID}
	}
	a.pidMu.RLock()
	pid := a.pid
	a.pidMu.RUnlock()
	if pid != 0 {
		return ProcessSelector{PID: pid}
	}
	return ProcessSelector{Tag: a.selector.Tag}
}

func (a *ACPStdioConn) pump() {
	defer close(a.doneCh)
	if a.stopAfter != nil {
		defer a.stopAfter()
	}
	var pipeWriteErr error
	for evt := range a.stream.Events() {
		a.recordMetadata(evt)
		if len(evt.Stdout) == 0 || pipeWriteErr != nil {
			continue
		}
		if _, err := a.pw.Write(evt.Stdout); err != nil {
			pipeWriteErr = err
		}
	}
	streamErr := a.stream.Wait()
	if streamErr != nil {
		_ = a.pw.CloseWithError(streamErr)
		a.endMu.Lock()
		a.pumpErr = streamErr
		a.endMu.Unlock()
		return
	}
	_ = a.pw.Close()
}

func (a *ACPStdioConn) recordMetadata(evt ProcessEvent) {
	if evt.StartedPID != 0 {
		a.pidMu.Lock()
		a.pid = evt.StartedPID
		a.pidMu.Unlock()
	}
	if len(evt.Stderr) > 0 {
		a.appendStderr(evt.Stderr)
	}
	if evt.End == nil {
		return
	}
	a.endMu.Lock()
	endCopy := *evt.End
	a.endEvt = &endCopy
	if evt.End.Error != "" && a.pumpErr == nil {
		a.pumpErr = fmt.Errorf("remote process end: %s", evt.End.Error)
	}
	a.endMu.Unlock()
}

func (a *ACPStdioConn) appendStderr(chunk []byte) {
	a.stderrMu.Lock()
	defer a.stderrMu.Unlock()
	// Keep bounded recent stderr (256 KiB) to aid diagnostics without unbounded growth.
	const maxStderr = 256 * 1024
	a.stderr = append(a.stderr, chunk...)
	if len(a.stderr) > maxStderr {
		a.stderr = append([]byte(nil), a.stderr[len(a.stderr)-maxStderr:]...)
	}
}
