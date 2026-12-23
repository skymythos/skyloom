package acpshim_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/acpshim"
)

type fakeChildProcess struct {
	inR  *io.PipeReader
	inW  *io.PipeWriter
	outR *io.PipeReader
	outW *io.PipeWriter
	errR *io.PipeReader
	errW *io.PipeWriter
	done chan int
}

func newFakeChild() *fakeChildProcess {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &fakeChildProcess{
		inR: inR, inW: inW,
		outR: outR, outW: outW,
		errR: errR, errW: errW,
		done: make(chan int, 1),
	}
}

func (f *fakeChildProcess) Stdin() io.WriteCloser { return f.inW }
func (f *fakeChildProcess) Stdout() io.ReadCloser { return f.outR }
func (f *fakeChildProcess) Stderr() io.ReadCloser { return f.errR }
func (f *fakeChildProcess) Wait() (int, error)    { return <-f.done, nil }

type stubStarter struct {
	startFn func(ctx context.Context, runtimeID string, extraArgs []string, dir string) (acpshim.ChildProcess, error)
}

func (s stubStarter) Start(ctx context.Context, runtimeID string, extraArgs []string, dir string) (acpshim.ChildProcess, error) {
	return s.startFn(ctx, runtimeID, extraArgs, dir)
}

func TestSessionRunnerReplayAndDeduplication(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var receivedChildLines []string

	starter := stubStarter{
		startFn: func(_ context.Context, runtimeID string, extraArgs []string, _ string) (acpshim.ChildProcess, error) {
			if runtimeID != "claude" || len(extraArgs) != 1 || extraArgs[0] != "--acp" {
				return nil, fmt.Errorf("unexpected args: runtime=%s args=%v", runtimeID, extraArgs)
			}
			child := newFakeChild()
			go func() {
				defer func() {
					_ = child.outW.Close()
					_ = child.errW.Close()
					child.done <- 0
				}()
				scanner := bufio.NewScanner(child.inR)
				scanner.Buffer(make([]byte, 64*1024), 4<<20)
				_, _ = io.WriteString(child.errW, "child-boot-ok\n")
				for scanner.Scan() {
					line := scanner.Text()
					mu.Lock()
					receivedChildLines = append(receivedChildLines, line)
					mu.Unlock()
					_, _ = io.WriteString(child.outW, "echo:"+line+"\n")
				}
			}()
			return child, nil
		},
	}

	hostOutR, hostOutW := io.Pipe()
	hostInR, hostInW := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		code, err := acpshim.Run(t.Context(), acpshim.Config{
			RuntimeID: "claude",
			ExtraArgs: []string{"--acp"},
			Starter:   starter,
		}, hostInR, hostOutW, io.Discard)
		_ = hostOutW.Close()
		if err == nil && code != 0 {
			err = fmt.Errorf("unexpected exit code %d", code)
		}
		errCh <- err
	}()

	// Drain outbound envelopes concurrently so unbuffered io.Pipe writes never block inbound reads.
	outCh := make(chan acpshim.OutboundEnvelope, 32)
	scanErrCh := make(chan error, 1)
	go func() {
		defer close(outCh)
		scanner := bufio.NewScanner(hostOutR)
		scanner.Buffer(make([]byte, 64*1024), 4<<20)
		for scanner.Scan() {
			var env acpshim.OutboundEnvelope
			if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
				scanErrCh <- err
				return
			}
			outCh <- env
		}
		scanErrCh <- scanner.Err()
	}()

	largePayload := strings.Repeat("x", 150*1024)
	hostIn := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"init"}`,
		fmt.Sprintf(`{"_shim_op":"send","client_frame_id":42,"line":"prompt:%s"}`, largePayload),
		// Duplicate client_frame_id 42 (retried after network blip) must be dropped.
		`{"_shim_op":"send","client_frame_id":42,"line":"prompt:duplicate-must-drop"}`,
	}, "\n") + "\n"
	if _, err := io.WriteString(hostInW, hostIn); err != nil {
		t.Fatalf("write hostIn: %v", err)
	}

	var envelopes []acpshim.OutboundEnvelope
	for len(envelopes) < 3 {
		select {
		case env, ok := <-outCh:
			if !ok {
				t.Fatal("outbound closed before initial 3 frames arrived")
			}
			envelopes = append(envelopes, env)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for initial frames")
		}
	}

	replayCmds := strings.Join([]string{
		`{"_shim_op":"replay","last_frame_id":1}`,
		`{"_shim_op":"replay","last_frame_id":999}`,
	}, "\n") + "\n"
	if _, err := io.WriteString(hostInW, replayCmds); err != nil {
		t.Fatalf("write replay cmds: %v", err)
	}
	_ = hostInW.Close()

	for env := range outCh {
		envelopes = append(envelopes, env)
	}
	if err := <-scanErrCh; err != nil {
		t.Fatalf("scan outbound: %v", err)
	}
	if runErr := <-errCh; runErr != nil {
		t.Fatalf("Run failed: %v", runErr)
	}

	mu.Lock()
	gotLines := append([]string(nil), receivedChildLines...)
	mu.Unlock()
	if len(gotLines) != 2 || !strings.HasPrefix(gotLines[1], "prompt:"+largePayload[:16]) {
		t.Fatalf("expected 2 deduplicated lines to child (150KiB intact), got count=%d", len(gotLines))
	}

	var sawReplayComplete, sawReplayErr bool
	for _, env := range envelopes {
		if env.Control == "replay_complete" {
			sawReplayComplete = true
		}
		if env.Control == "replay_error" {
			sawReplayErr = true
		}
	}
	if !sawReplayComplete || !sawReplayErr {
		t.Fatalf("expected both replay_complete and replay_error envelopes, got=%v", envelopes)
	}
}

func TestSessionRunnerPassthroughConfigAndDecodeEdges(t *testing.T) {
	t.Parallel()

	starter := stubStarter{
		startFn: func(_ context.Context, _ string, _ []string, _ string) (acpshim.ChildProcess, error) {
			child := newFakeChild()
			go func() {
				_, _ = io.WriteString(child.outW, "raw-out\n")
				_, _ = io.WriteString(child.errW, "raw-err\n")
				_ = child.outW.Close()
				_ = child.errW.Close()
				child.done <- 7
			}()
			return child, nil
		},
	}

	var outBuf, errBuf bytes.Buffer
	code, err := acpshim.Run(t.Context(), acpshim.Config{
		RuntimeID:   "codex",
		Passthrough: true,
		Starter:     starter,
	}, strings.NewReader("hi\n"), &outBuf, &errBuf)
	if err != nil || code != 7 {
		t.Fatalf("expected exit code 7 with nil error, got code=%d err=%v", code, err)
	}
	if outBuf.String() != "raw-out\n" || errBuf.String() != "raw-err\n" {
		t.Fatalf("passthrough output mismatch: out=%q err=%q", outBuf.String(), errBuf.String())
	}

	if _, err := acpshim.Run(t.Context(), acpshim.Config{}, nil, &outBuf, &errBuf); !errors.Is(err, acpshim.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for missing runtime, got %v", err)
	}
	if _, err := acpshim.Run(t.Context(), acpshim.Config{RuntimeID: "claude", MaxFrames: -1}, nil, &outBuf, &errBuf); !errors.Is(err, acpshim.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative max frames, got %v", err)
	}
	if _, err := acpshim.Run(t.Context(), acpshim.Config{RuntimeID: "nonexistent"}, nil, &outBuf, &errBuf); !errors.Is(err, acpshim.ErrUnknownRuntime) {
		t.Fatalf("expected ErrUnknownRuntime with default CatalogStarter, got %v", err)
	}

	// Verify DecodeInboundLine discriminates control envelopes vs raw JSON-RPC lines vs plain strings.
	if _, isEnv := acpshim.DecodeInboundLine(`{"jsonrpc":"2.0","id":1}`); isEnv {
		t.Fatal("expected plain JSON-RPC line not to be treated as shim envelope")
	}
	if _, isEnv := acpshim.DecodeInboundLine(`not-json`); isEnv {
		t.Fatal("expected non-JSON line not to be treated as shim envelope")
	}
	env, isEnv := acpshim.DecodeInboundLine(`{"_shim_op":"replay","last_frame_id":5}`)
	if !isEnv || env.ShimOp != "replay" || env.LastFrameID != 5 {
		t.Fatalf("unexpected decoded envelope: isEnv=%v env=%+v", isEnv, env)
	}
}

func TestSessionRunnerExitsWhenChildDiesBeforeHostStdinCloses(t *testing.T) {
	t.Parallel()

	starter := stubStarter{
		startFn: func(_ context.Context, _ string, _ []string, _ string) (acpshim.ChildProcess, error) {
			child := newFakeChild()
			go func() {
				_, _ = io.WriteString(child.outW, "boot\n")
				_ = child.outW.Close()
				_ = child.errW.Close()
				child.done <- 13
			}()
			return child, nil
		},
	}

	hostInR, hostInW := io.Pipe()
	defer func() { _ = hostInW.Close() }()

	done := make(chan struct{})
	var gotCode int
	var gotErr error
	go func() {
		defer close(done)
		gotCode, gotErr = acpshim.Run(t.Context(), acpshim.Config{
			RuntimeID: "claude",
			Starter:   starter,
		}, hostInR, io.Discard, io.Discard)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("acpshim.Run blocked waiting on open host stdin after child exited")
	}
	if gotErr != nil || gotCode != 13 {
		t.Fatalf("expected clean child exit code 13, got code=%d err=%v", gotCode, gotErr)
	}
}
