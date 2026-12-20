package acpshim

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// Config configures an acp-stdio-shim execution session.
type Config struct {
	RuntimeID    string
	ExtraArgs    []string
	WorkDir      string
	MaxFrames    int
	MaxBytes     int
	MaxLineBytes int
	Passthrough  bool
	Starter      ProcessStarter
}

// Run executes the configured Agent CLI subprocess, forwarding stdio frames through
// an in-memory bounded FrameRing to support reconnect replay and input deduplication.
func Run(ctx context.Context, cfg Config, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	resolved, err := resolveConfig(cfg)
	if err != nil {
		return 1, err
	}
	ring, err := NewFrameRing(resolved.MaxFrames, resolved.MaxBytes)
	if err != nil {
		return 1, err
	}
	child, err := resolved.Starter.Start(ctx, resolved.RuntimeID, resolved.ExtraArgs, resolved.WorkDir)
	if err != nil {
		return 1, err
	}

	runner := &sessionRunner{
		cfg:     resolved,
		ring:    ring,
		deduper: newClientDeduper(defaultClientDedupeCapacity),
		child:   child,
		stdout:  stdout,
		stderr:  stderr,
	}
	return runner.drive(ctx, stdin)
}

func resolveConfig(cfg Config) (Config, error) {
	cfg.RuntimeID = strings.TrimSpace(cfg.RuntimeID)
	if cfg.RuntimeID == "" {
		return cfg, fmt.Errorf("%w: runtime is required", ErrInvalidConfig)
	}
	if cfg.MaxFrames == 0 {
		cfg.MaxFrames = DefaultMaxFrames
	}
	if cfg.MaxBytes == 0 {
		cfg.MaxBytes = DefaultMaxBytes
	}
	if cfg.MaxLineBytes == 0 {
		cfg.MaxLineBytes = DefaultMaxLineBytes
	}
	if cfg.MaxFrames < 0 || cfg.MaxBytes < 0 || cfg.MaxLineBytes <= 0 {
		return cfg, fmt.Errorf("%w: buffer and line limits must be positive", ErrInvalidConfig)
	}
	if cfg.Starter == nil {
		cfg.Starter = CatalogStarter{}
	}
	return cfg, nil
}

type sessionRunner struct {
	cfg     Config
	ring    *FrameRing
	deduper *clientDeduper
	child   ChildProcess
	stdout  io.Writer
	stderr  io.Writer
	outMu   sync.Mutex
}

func (s *sessionRunner) drive(ctx context.Context, stdin io.Reader) (int, error) {
	var outWG sync.WaitGroup
	errCh := make(chan error, 3)

	outWG.Add(2)
	go safego.Run("acpshim.pumpStdout", func() { s.pumpChildOutput(&outWG, errCh, "stdout", s.child.Stdout()) })
	go safego.Run("acpshim.pumpStderr", func() { s.pumpChildOutput(&outWG, errCh, "stderr", s.child.Stderr()) })

	inCtx, cancelIn := context.WithCancel(ctx)
	defer cancelIn()
	inDone := make(chan struct{})
	go safego.Run("acpshim.hostInputLoop", func() { s.runHostInputLoop(inCtx, stdin, inDone, errCh) })

	outWG.Wait()
	code, waitErr := s.child.Wait()
	cancelIn()
	_ = s.child.Stdin().Close()
	select {
	case <-inDone:
	default:
	}
	return collectDriveResult(code, waitErr, errCh)
}

func (s *sessionRunner) runHostInputLoop(ctx context.Context, stdin io.Reader, done chan<- struct{}, errCh chan<- error) {
	defer close(done)
	err := s.pumpHostInput(ctx, stdin)
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	select {
	case errCh <- err:
	default:
	}
}

func collectDriveResult(code int, waitErr error, errCh <-chan error) (int, error) {
	for {
		select {
		case pumpErr := <-errCh:
			if waitErr == nil && pumpErr != nil {
				return 1, pumpErr
			}
		default:
			return code, waitErr
		}
	}
}

func (s *sessionRunner) pumpChildOutput(wg *sync.WaitGroup, errCh chan<- error, stream string, r io.ReadCloser) {
	defer wg.Done()
	defer func() { _ = r.Close() }()

	err := scanLines(r, s.cfg.MaxLineBytes, func(line string) error {
		return s.pushAndEmitChildFrame(stream, line)
	})
	if err == nil {
		return
	}
	select {
	case errCh <- fmt.Errorf("acpshim: read child %s: %w", stream, err):
	default:
	}
}

func (s *sessionRunner) pushAndEmitChildFrame(stream, line string) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	frame := s.ring.Push(stream, line)
	return s.emitChildFrameLocked(frame)
}

func (s *sessionRunner) pumpHostInput(ctx context.Context, stdin io.Reader) error {
	defer func() { _ = s.child.Stdin().Close() }()
	if stdin == nil {
		return nil
	}
	return scanLines(stdin, s.cfg.MaxLineBytes, func(line string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return s.handleInboundLine(line)
	})
}

func (s *sessionRunner) handleInboundLine(raw string) error {
	env, isEnvelope := DecodeInboundLine(raw)
	if !isEnvelope {
		return s.writeChildLine(raw)
	}
	if env.ShimOp == "replay" {
		return s.handleReplay(env.LastFrameID)
	}
	if !s.deduper.Accept(env.ClientFrameID) {
		return nil
	}
	if env.Line == "" {
		return nil
	}
	return s.writeChildLine(env.Line)
}

func (s *sessionRunner) handleReplay(lastFrameID uint64) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()

	frames, err := s.ring.ReplayAfter(lastFrameID)
	if err != nil {
		return s.writeEnvelopeLocked(OutboundEnvelope{
			Control: "replay_error",
			Error:   err.Error(),
		})
	}
	lastSent := lastFrameID
	for _, frame := range frames {
		if err := s.emitChildFrameLocked(frame); err != nil {
			return err
		}
		lastSent = frame.FrameID
	}
	return s.writeEnvelopeLocked(OutboundEnvelope{
		FrameID: lastSent,
		Control: "replay_complete",
	})
}

func (s *sessionRunner) writeChildLine(line string) error {
	_, err := io.WriteString(s.child.Stdin(), line+"\n")
	if errors.Is(err, io.ErrClosedPipe) {
		return nil
	}
	return err
}

func (s *sessionRunner) emitChildFrameLocked(frame BufferedFrame) error {
	if s.cfg.Passthrough {
		target := s.stdout
		if frame.Stream == "stderr" && s.stderr != nil {
			target = s.stderr
		}
		_, err := io.WriteString(target, frame.Line+"\n")
		return err
	}
	return s.writeEnvelopeLocked(OutboundEnvelope{
		FrameID: frame.FrameID,
		Stream:  frame.Stream,
		Line:    frame.Line,
	})
}

func (s *sessionRunner) writeEnvelopeLocked(env OutboundEnvelope) error {
	encoded, err := json.Marshal(env)
	if err != nil {
		return err
	}
	_, err = s.stdout.Write(append(encoded, '\n'))
	return err
}

func scanLines(r io.Reader, maxLineBytes int, fn func(string) error) error {
	scanner := bufio.NewScanner(r)
	initial := min(64*1024, maxLineBytes)
	scanner.Buffer(make([]byte, initial), maxLineBytes)
	for scanner.Scan() {
		if err := fn(scanner.Text()); err != nil {
			return err
		}
	}
	return scanner.Err()
}
