// Package terminalbroker owns Sandbox-local pseudo-terminal processes and a
// versioned WebSocket protocol. Browser authentication remains at the Control
// Plane and Sandbox Gateway; the broker receives only the already-authorized
// subject and target selected by its caller.
package terminalbroker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/coder/websocket"
	"github.com/creack/pty"
)

const (
	ProtocolVersion = "1"
	Subprotocol     = "fusion.terminal.v1"

	FrameHello  = "hello"
	FrameInput  = "input"
	FrameOutput = "output"
	FrameResize = "resize"
	FrameAck    = "ack"
	FrameExit   = "exit"
	FrameError  = "error"
)

var ErrForbidden = errors.New("terminal target is forbidden")

type Frame struct {
	Type      string `json:"type"`
	Version   string `json:"version,omitempty"`
	Seq       uint64 `json:"seq,omitempty"`
	LastSeq   uint64 `json:"lastSeq,omitempty"`
	Data      string `json:"data,omitempty"`
	Cols      uint16 `json:"cols,omitempty"`
	Rows      uint16 `json:"rows,omitempty"`
	Code      int    `json:"code,omitempty"`
	Signal    string `json:"signal,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	Message   string `json:"message,omitempty"`
}

type Command struct {
	Path string
	Args []string
	Dir  string
	Env  []string
	// IsolatedEnvironment takes Env as the complete environment.
	IsolatedEnvironment bool
}

type Target struct {
	ID      string
	UserID  string
	Command Command
	// Transient makes the connection the sole owner of the running PTY.
	// Output after attachment is never retained for a later connection.
	Transient bool
}

type Resolver func(context.Context, *http.Request) (Target, error)

type Config struct {
	Context           context.Context
	Resolve           Resolver
	ReconnectGrace    time.Duration
	MaxReplayBytes    int
	KeepDetachedAlive bool
	Activity          interface{ Begin() func() }
}

type Broker struct {
	ctx               context.Context
	cancel            context.CancelFunc
	resolve           Resolver
	reconnectGrace    time.Duration
	maxReplayBytes    int
	keepDetachedAlive bool
	mu                sync.Mutex
	sessions          map[string]*session
	closed            bool
	activity          interface{ Begin() func() }
}

type session struct {
	broker  *Broker
	target  Target
	command *exec.Cmd

	terminal    *os.File
	mu          sync.Mutex
	frames      []Frame
	replayBytes int
	nextSeq     uint64
	client      *terminalClient
	attached    bool
	exit        *Frame
	cleanup     *time.Timer
	closed      bool
	done        chan struct{}
	unregister  func()
}

type terminalClient struct {
	connection *websocket.Conn
	frames     chan Frame
	done       chan struct{}
	once       sync.Once
}

func New(config Config) (*Broker, error) {
	if config.Resolve == nil {
		return nil, errors.New("terminal broker requires a target resolver")
	}
	if config.Context == nil {
		config.Context = context.Background()
	}
	if config.ReconnectGrace <= 0 {
		config.ReconnectGrace = 10 * time.Minute
	}
	if config.MaxReplayBytes <= 0 {
		config.MaxReplayBytes = 1 << 20
	}
	ctx, cancel := context.WithCancel(config.Context)
	return &Broker{
		ctx:               ctx,
		cancel:            cancel,
		resolve:           config.Resolve,
		reconnectGrace:    config.ReconnectGrace,
		maxReplayBytes:    config.MaxReplayBytes,
		keepDetachedAlive: config.KeepDetachedAlive,
		sessions:          make(map[string]*session),
		activity:          config.Activity,
	}, nil
}

func (b *Broker) Handler() http.Handler {
	return http.HandlerFunc(b.serveHTTP)
}

// Active reports attached Web terminal sockets only. A detached PTY retained
// for reconnect replay is intentionally idle.
func (b *Broker) Active() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, value := range b.sessions {
		value.mu.Lock()
		active := value.client != nil && !value.closed
		value.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func (b *Broker) serveHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	target, err := b.resolve(request.Context(), request)
	if err != nil || validateTarget(target) != nil {
		http.Error(writer, "terminal target unavailable", http.StatusForbidden)
		return
	}
	connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		return
	}
	connection.SetReadLimit(64 << 10)
	if connection.Subprotocol() != Subprotocol {
		_ = connection.Close(websocket.StatusPolicyViolation, "terminal subprotocol required")
		return
	}
	hello, valid := readTerminalHello(request.Context(), connection)
	if !valid {
		_ = writeJSON(request.Context(), connection, Frame{Type: FrameError, ErrorCode: "invalid_hello", Message: "terminal hello is invalid"})
		_ = connection.Close(websocket.StatusPolicyViolation, "invalid terminal hello")
		return
	}
	value, err := b.acquire(target, hello.Cols, hello.Rows)
	if err != nil {
		_ = writeJSON(request.Context(), connection, Frame{Type: FrameError, ErrorCode: "terminal_unavailable", Message: "terminal process is unavailable"})
		_ = connection.Close(websocket.StatusInternalError, "terminal unavailable")
		return
	}
	if b.activity != nil {
		defer b.activity.Begin()()
	}
	if target.Transient {
		// Keep this target occupied until the old process has stopped.
		defer b.closeTransient(value)
	}
	value.attach(request.Context(), connection, hello.LastSeq)
}

func readTerminalHello(ctx context.Context, connection *websocket.Conn) (Frame, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, payload, err := connection.Read(ctx)
	var hello Frame
	valid := err == nil && json.Unmarshal(payload, &hello) == nil &&
		hello.Type == FrameHello && hello.Version == ProtocolVersion && validSize(hello.Cols, hello.Rows)
	return hello, valid
}

func validateTarget(target Target) error {
	if strings.TrimSpace(target.ID) == "" || strings.TrimSpace(target.UserID) == "" || strings.TrimSpace(target.Command.Path) == "" || strings.ContainsAny(target.Command.Path, "\r\n") {
		return errors.New("terminal target identity and command are required")
	}
	if target.Command.Dir != "" && (!filepath.IsAbs(target.Command.Dir) || filepath.Clean(target.Command.Dir) != target.Command.Dir) {
		return errors.New("terminal working directory must be absolute and clean")
	}
	return nil
}

func validSize(cols, rows uint16) bool {
	return cols >= 2 && rows >= 2 && cols <= 1000 && rows <= 1000
}

func (b *Broker) acquire(target Target, cols, rows uint16) (*session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("terminal broker is closed")
	}
	if value := b.sessions[target.ID]; value != nil {
		if value.target.UserID != target.UserID || value.target.Transient || target.Transient {
			return nil, ErrForbidden
		}
		value.resize(cols, rows)
		return value, nil
	}
	command := exec.CommandContext(b.ctx, target.Command.Path, target.Command.Args...)
	command.Dir = target.Command.Dir
	if !target.Command.IsolatedEnvironment {
		command.Env = os.Environ()
	}
	command.Env = append(command.Env, target.Command.Env...)
	command.Env = append(command.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	// PTY 启动器自行 Setsid；只取消该会话进程组，不能再叠加 Setpgid。
	command.Cancel = func() error { return killTerminalGroup(command) }
	command.WaitDelay = 2 * time.Second
	terminal, err := pty.StartWithSize(command, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	var unregister func()
	if registrar, ok := b.activity.(interface{ RegisterInteractiveShell(int) func() }); ok && command.Process != nil {
		unregister = registrar.RegisterInteractiveShell(command.Process.Pid)
	}
	value := &session{broker: b, target: target, command: command, terminal: terminal, nextSeq: 1, done: make(chan struct{}), unregister: unregister}
	b.sessions[target.ID] = value
	go safego.Run("terminalbroker.readOutput", value.readOutput)
	go safego.Run("terminalbroker.wait", value.wait)
	return value, nil
}

func (s *session) attach(ctx context.Context, connection *websocket.Conn, lastSeq uint64) {
	client := &terminalClient{connection: connection, frames: make(chan Frame, 64), done: make(chan struct{})}
	replay, previous := s.attachClient(client, lastSeq)
	if previous != nil {
		previous.stop(websocket.StatusPolicyViolation, "terminal lease replaced")
	}
	writerDone := make(chan struct{})
	go safego.Run("terminalbroker.forwardOutput", func() {
		defer close(writerDone)
		client.forwardOutput(ctx, replay)
	})
	for {
		_, payload, err := connection.Read(ctx)
		if err != nil {
			break
		}
		var frame Frame
		if json.Unmarshal(payload, &frame) != nil || s.apply(frame) != nil {
			_ = writeJSON(ctx, connection, Frame{Type: FrameError, ErrorCode: "invalid_frame", Message: "terminal frame is invalid"})
			break
		}
	}
	client.stop(websocket.StatusNormalClosure, "terminal detached")
	<-writerDone
	s.detach(client)
}

func (s *session) attachClient(client *terminalClient, lastSeq uint64) ([]Frame, *terminalClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cleanup != nil {
		s.cleanup.Stop()
		s.cleanup = nil
	}
	previous := s.client
	s.client = client
	s.attached = true
	if s.target.Transient {
		lastSeq = 0
	}
	replay := make([]Frame, 0, len(s.frames)+1)
	for _, frame := range s.frames {
		if frame.Seq > lastSeq {
			replay = append(replay, frame)
		}
	}
	if s.exit != nil && s.exit.Seq > lastSeq {
		replay = append(replay, *s.exit)
	}
	if s.target.Transient {
		s.frames = nil
		s.replayBytes = 0
	}
	return replay, previous
}

func (c *terminalClient) forwardOutput(ctx context.Context, replay []Frame) {
	for _, frame := range replay {
		if writeJSON(ctx, c.connection, frame) != nil {
			return
		}
	}
	for {
		select {
		case frame := <-c.frames:
			if writeJSON(ctx, c.connection, frame) != nil {
				return
			}
		case <-c.done:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *session) apply(frame Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("terminal is closed")
	}
	switch frame.Type {
	case FrameInput:
		data, err := base64.StdEncoding.DecodeString(frame.Data)
		if err != nil || len(data) > 32<<10 {
			return errors.New("invalid terminal input")
		}
		_, err = s.terminal.Write(data)
		return err
	case FrameResize:
		if !validSize(frame.Cols, frame.Rows) {
			return errors.New("invalid terminal size")
		}
		return pty.Setsize(s.terminal, &pty.Winsize{Cols: frame.Cols, Rows: frame.Rows})
	case FrameAck:
		index := 0
		for index < len(s.frames) && s.frames[index].Seq <= frame.Seq {
			decoded, _ := base64.StdEncoding.DecodeString(s.frames[index].Data)
			s.replayBytes -= len(decoded)
			index++
		}
		s.frames = append([]Frame(nil), s.frames[index:]...)
		return nil
	default:
		return errors.New("unsupported terminal frame")
	}
}

func (s *session) resize(cols, rows uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && validSize(cols, rows) {
		_ = pty.Setsize(s.terminal, &pty.Winsize{Cols: cols, Rows: rows})
	}
}

func (s *session) readOutput() {
	buffer := make([]byte, 32<<10)
	for {
		count, err := s.terminal.Read(buffer)
		if count > 0 {
			s.publishOutput(buffer[:count])
		}
		if err != nil {
			return
		}
	}
}

func (s *session) publishOutput(data []byte) {
	frame := Frame{Type: FrameOutput, Data: base64.StdEncoding.EncodeToString(data)}
	s.mu.Lock()
	frame.Seq = s.nextSeq
	s.nextSeq++
	if !s.target.Transient || !s.attached {
		// Before the first attachment keep the startup prompt. In a
		// transient session, input is accepted only after this buffer is
		// cleared and a client is attached.
		s.frames = append(s.frames, frame)
		s.replayBytes += len(data)
		for len(s.frames) > 1 && s.replayBytes > s.broker.maxReplayBytes {
			decoded, _ := base64.StdEncoding.DecodeString(s.frames[0].Data)
			s.replayBytes -= len(decoded)
			s.frames = s.frames[1:]
		}
	}
	client := s.client
	s.mu.Unlock()
	if client != nil {
		select {
		case client.frames <- frame:
		default:
			client.stop(websocket.StatusPolicyViolation, "terminal client is too slow")
		}
	}
}

func (s *session) wait() {
	defer close(s.done)
	if s.unregister != nil {
		defer s.unregister()
	}
	err := s.command.Wait()
	code, signal := 0, ""
	if err != nil {
		code = -1
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exitErr.ExitCode()
		}
	}
	s.mu.Lock()
	frame := Frame{Type: FrameExit, Seq: s.nextSeq, Code: code, Signal: signal}
	s.nextSeq++
	s.exit = &frame
	client := s.client
	s.closed = true
	if s.broker != nil && s.broker.keepDetachedAlive && client == nil && !s.target.Transient {
		s.scheduleCleanupLocked()
	}
	s.mu.Unlock()
	if client == nil {
		return
	}
	select {
	case client.frames <- frame:
	default:
		client.stop(websocket.StatusPolicyViolation, "terminal client is too slow")
	}
}

func (s *session) detach(client *terminalClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != client {
		return
	}
	s.client = nil
	if s.target.Transient {
		return
	}
	if s.broker != nil && s.broker.keepDetachedAlive && s.exit == nil {
		return
	}
	s.scheduleCleanupLocked()
}

func (s *session) scheduleCleanupLocked() {
	if s.cleanup != nil {
		s.cleanup.Stop()
	}
	s.cleanup = time.AfterFunc(s.broker.reconnectGrace, func() { s.broker.remove(s.target.ID, s) })
}

func (c *terminalClient) stop(status websocket.StatusCode, reason string) {
	c.once.Do(func() {
		close(c.done)
		_ = c.connection.Close(status, reason)
	})
}

func (b *Broker) remove(id string, expected *session) {
	b.mu.Lock()
	if b.sessions[id] == expected {
		delete(b.sessions, id)
	}
	b.mu.Unlock()
	_ = expected.close()
}

func (b *Broker) closeTransient(value *session) {
	// Preserve the owner fence until process exit can be confirmed.
	if value.close() != nil {
		go safego.Run("terminalbroker.forgetTransient", func() { <-value.done; b.forgetTransient(value) })
		return
	}
	b.forgetTransient(value)
}

func (b *Broker) forgetTransient(value *session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions[value.target.ID] == value {
		delete(b.sessions, value.target.ID)
	}
}

func (s *session) close() error {
	s.mu.Lock()
	if s.cleanup != nil {
		s.cleanup.Stop()
	}
	client := s.client
	s.client = nil
	s.closed = true
	terminal := s.terminal
	command := s.command
	exited := s.exit != nil
	s.mu.Unlock()
	if client != nil {
		client.stop(websocket.StatusGoingAway, "terminal session closed")
	}
	if terminal != nil {
		_ = terminal.Close()
	}
	if command == nil || command.Process == nil {
		return nil
	}
	return stopDirectTerminal(command, exited, s.done)
}

// stopDirectTerminal 仅停止仍在运行的 PTY 会话；正常退出后不再杀其后台服务。
func stopDirectTerminal(command *exec.Cmd, exited bool, done <-chan struct{}) error {
	if !exited {
		if err := killTerminalGroup(command); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
	}
	// wait 是唯一 Wait 所有者；关闭只等待它完成，避免重复回收进程。
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return errors.New("terminal process shutdown deadline exceeded")
	}
}

func killTerminalGroup(command *exec.Cmd) error {
	if command.Process == nil {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

func (b *Broker) Close() error {
	b.cancel()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	values := make([]*session, 0, len(b.sessions))
	for _, value := range b.sessions {
		values = append(values, value)
	}
	b.sessions = make(map[string]*session)
	b.mu.Unlock()
	var result error
	for _, value := range values {
		result = errors.Join(result, value.close())
	}
	return result
}

func writeJSON(ctx context.Context, connection *websocket.Conn, frame Frame) error {
	payload, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return connection.Write(ctx, websocket.MessageText, payload)
}

func terminalSize(file *os.File) (uint16, uint16, error) {
	size, err := pty.GetsizeFull(file)
	if err != nil {
		return 0, 0, err
	}
	return size.Cols, size.Rows, nil
}
