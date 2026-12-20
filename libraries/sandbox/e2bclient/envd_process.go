package e2bclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
)

const (
	connectFlagData      byte = 0x00
	connectFlagEndStream byte = 0x02
	maxConnectFrameBytes      = 16 << 20
)

// Signal mirrors E2B envd process.Signal values.
type Signal string

const (
	SignalSIGTERM Signal = "SIGNAL_SIGTERM"
	SignalSIGKILL Signal = "SIGNAL_SIGKILL"
)

// ProcessConfig describes the remote process to start via envd process.Process/Start.
type ProcessConfig struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args,omitempty"`
	Envs map[string]string `json:"envs,omitempty"`
	Cwd  string            `json:"cwd,omitempty"`
}

// StartProcessRequest models envd process.StartRequest.
type StartProcessRequest struct {
	Process ProcessConfig `json:"process"`
	Tag     string        `json:"tag,omitempty"`
}

// ProcessSelector identifies a running remote process by PID or Tag (mutually exclusive oneof).
type ProcessSelector struct {
	PID uint32 `json:"pid,omitempty"`
	Tag string `json:"tag,omitempty"`
}

func (s ProcessSelector) normalize() (ProcessSelector, error) {
	if s.PID != 0 {
		return ProcessSelector{PID: s.PID}, nil
	}
	if tag := strings.TrimSpace(s.Tag); tag != "" {
		return ProcessSelector{Tag: tag}, nil
	}
	return ProcessSelector{}, fmt.Errorf("%w: selector pid or tag is required", ErrInvalidArgument)
}

// ProcessEvent is a normalized event decoded from envd process Start/Connect streams.
type ProcessEvent struct {
	StartedPID uint32
	Stdout     []byte
	Stderr     []byte
	End        *ProcessEndEvent
	KeepAlive  bool
}

// ProcessEndEvent captures process termination details from envd.
type ProcessEndEvent struct {
	ExitCode int32
	Exited   bool
	Status   string
	Error    string
}

type rawStreamEnvelope struct {
	Event *rawProcessEvent `json:"event,omitempty"`
}

type rawProcessStart struct {
	PID uint32 `json:"pid"`
}

type rawProcessEvent struct {
	Start     *rawProcessStart `json:"start,omitempty"`
	Data      *rawProcessData  `json:"data,omitempty"`
	End       *rawProcessEnd   `json:"end,omitempty"`
	KeepAlive *json.RawMessage `json:"keepalive,omitempty"`
}

type rawProcessData struct {
	Stdout []byte `json:"stdout,omitempty"`
	Stderr []byte `json:"stderr,omitempty"`
}

type rawProcessEnd struct {
	ExitCode int32   `json:"exitCode"`
	Exited   bool    `json:"exited"`
	Status   string  `json:"status,omitempty"`
	Error    *string `json:"error,omitempty"`
}

type connectEndStream struct {
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// StartProcess starts a remote process and streams its ProcessEvents via ConnectRPC.
// Callers must consume Events() until closed or invoke Close() to release the HTTP stream.
func (c *Client) StartProcess(ctx context.Context, target EnvdTarget, req StartProcessRequest) (*ProcessStream, error) {
	if strings.TrimSpace(req.Process.Cmd) == "" {
		return nil, fmt.Errorf("%w: process.cmd is required", ErrInvalidArgument)
	}
	return c.openProcessStream(ctx, target, "StartProcess", "/process.Process/Start", req)
}

// ConnectProcess attaches to an existing process by PID or Tag and streams its ProcessEvents.
func (c *Client) ConnectProcess(ctx context.Context, target EnvdTarget, selector ProcessSelector) (*ProcessStream, error) {
	sel, err := selector.normalize()
	if err != nil {
		return nil, err
	}
	body := struct {
		Process ProcessSelector `json:"process"`
	}{Process: sel}
	return c.openProcessStream(ctx, target, "ConnectProcess", "/process.Process/Connect", body)
}

// SendProcessInput sends raw bytes to the remote process stdin via ConnectRPC unary call.
func (c *Client) SendProcessInput(ctx context.Context, target EnvdTarget, selector ProcessSelector, stdin []byte) error {
	sel, err := selector.normalize()
	if err != nil {
		return err
	}
	payload := struct {
		Process ProcessSelector `json:"process"`
		Input   struct {
			Stdin []byte `json:"stdin"`
		} `json:"input"`
	}{Process: sel}
	payload.Input.Stdin = stdin
	return c.doEnvdUnaryJSON(ctx, target, "SendProcessInput", "/process.Process/SendInput", payload)
}

// SendProcessSignal delivers a POSIX signal to the remote process.
func (c *Client) SendProcessSignal(ctx context.Context, target EnvdTarget, selector ProcessSelector, sig Signal) error {
	sel, err := selector.normalize()
	if err != nil {
		return err
	}
	payload := struct {
		Process ProcessSelector `json:"process"`
		Signal  Signal          `json:"signal"`
	}{Process: sel, Signal: sig}
	return c.doEnvdUnaryJSON(ctx, target, "SendProcessSignal", "/process.Process/SendSignal", payload)
}

// ProcessStream receives sequenced ConnectRPC events from StartProcess or ConnectProcess.
type ProcessStream struct {
	cancel  context.CancelFunc
	events  chan ProcessEvent
	waitErr error
	doneCh  chan struct{}
}

// Events returns the stream of decoded ProcessEvents. It closes when the stream ends.
func (s *ProcessStream) Events() <-chan ProcessEvent {
	return s.events
}

// Wait blocks until the stream finishes and returns any terminal stream error (idempotent across calls).
func (s *ProcessStream) Wait() error {
	<-s.doneCh
	return s.waitErr
}

// Close cancels the underlying HTTP stream and waits for the reader goroutine to exit.
func (s *ProcessStream) Close() {
	if s == nil {
		return
	}
	s.cancel()
	<-s.doneCh
}

func (c *Client) openProcessStream(ctx context.Context, target EnvdTarget, op, path string, reqPayload any) (*ProcessStream, error) {
	base, err := c.resolveEnvdBaseURL(target)
	if err != nil {
		return nil, err
	}
	framedReq, err := encodeConnectJSONFrame(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("e2bclient %s: encode frame: %w", op, err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(streamCtx, http.MethodPost, base+path, bytes.NewReader(framedReq))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("e2bclient %s: build request: %w", op, err)
	}
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("Connect-Protocol-Version", "1")
	c.applyEnvdAuth(req, target)

	resp, err := c.dataClient.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("e2bclient %s: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		cancel()
		return nil, readAPIError(op, resp)
	}
	stream := &ProcessStream{
		cancel: cancel,
		events: make(chan ProcessEvent, 32),
		doneCh: make(chan struct{}),
	}
	go pumpConnectStream(streamCtx, op, resp.Body, stream)
	return stream, nil
}

func pumpConnectStream(ctx context.Context, op string, body io.ReadCloser, stream *ProcessStream) {
	defer close(stream.doneCh)
	defer close(stream.events)
	defer func() { _ = body.Close() }()

	stream.waitErr = readAllConnectFrames(ctx, op, body, stream.events)
}

func readAllConnectFrames(ctx context.Context, op string, body io.Reader, out chan<- ProcessEvent) error {
	reader := bufio.NewReaderSize(body, 64*1024)
	for {
		flags, payload, err := readConnectFrame(reader)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("e2bclient %s: read frame: %w", op, err)
		}
		if flags == connectFlagEndStream {
			return parseConnectEndStream(op, payload)
		}
		if flags != connectFlagData {
			return fmt.Errorf("e2bclient %s: unsupported connect frame flags 0x%02x", op, flags)
		}
		event, ok, err := decodeProcessEvent(payload)
		if err != nil {
			return fmt.Errorf("e2bclient %s: decode event: %w", op, err)
		}
		if !ok {
			continue
		}
		select {
		case out <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func decodeProcessEvent(payload []byte) (ProcessEvent, bool, error) {
	var env rawStreamEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return ProcessEvent{}, false, err
	}
	if env.Event == nil {
		return ProcessEvent{}, false, nil
	}
	raw := env.Event
	var evt ProcessEvent
	if raw.Start != nil {
		evt.StartedPID = raw.Start.PID
	}
	if raw.Data != nil {
		evt.Stdout = raw.Data.Stdout
		evt.Stderr = raw.Data.Stderr
	}
	if raw.End != nil {
		errMsg := ""
		if raw.End.Error != nil {
			errMsg = *raw.End.Error
		}
		evt.End = &ProcessEndEvent{
			ExitCode: raw.End.ExitCode,
			Exited:   raw.End.Exited,
			Status:   raw.End.Status,
			Error:    errMsg,
		}
	}
	evt.KeepAlive = raw.KeepAlive != nil
	return evt, true, nil
}

func (c *Client) doEnvdUnaryJSON(ctx context.Context, target EnvdTarget, op, path string, reqPayload any) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && c.cfg.ControlTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.cfg.ControlTimeout)
		defer cancel()
	}
	base, err := c.resolveEnvdBaseURL(target)
	if err != nil {
		return err
	}
	bodyReader, err := marshalOptionalJSON(reqPayload)
	if err != nil {
		return fmt.Errorf("e2bclient %s: marshal request: %w", op, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bodyReader)
	if err != nil {
		return fmt.Errorf("e2bclient %s: build request: %w", op, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	c.applyEnvdAuth(req, target)

	resp, err := c.dataClient.Do(req)
	if err != nil {
		return fmt.Errorf("e2bclient %s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError(op, resp)
	}
	drainResponseTail(resp.Body)
	return nil
}

func encodeConnectJSONFrame(v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return EncodeConnectFrame(connectFlagData, payload)
}

// EncodeConnectFrame wraps payload with the 5-byte Connect streaming envelope header.
func EncodeConnectFrame(flags byte, payload []byte) ([]byte, error) {
	n := len(payload)
	if n < 0 || n > maxConnectFrameBytes || uint64(n) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: frame size %d exceeds limit", ErrInvalidArgument, n)
	}
	buf := make([]byte, 5+n)
	buf[0] = flags
	binary.BigEndian.PutUint32(buf[1:5], uint32(n))
	copy(buf[5:], payload)
	return buf, nil
}

func readConnectFrame(r io.Reader) (byte, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[1:5])
	if length > maxConnectFrameBytes {
		return 0, nil, fmt.Errorf("connect frame length %d exceeds max %d", length, maxConnectFrameBytes)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

func parseConnectEndStream(op string, payload []byte) error {
	var end connectEndStream
	if err := json.Unmarshal(payload, &end); err != nil {
		return fmt.Errorf("e2bclient %s: decode end stream: %w", op, err)
	}
	if end.Error == nil {
		return nil
	}
	return &APIError{
		Op:         op,
		StatusCode: connectCodeToHTTPStatus(end.Error.Code),
		Code:       end.Error.Code,
		Message:    end.Error.Message,
		Err:        classifyConnectCode(end.Error.Code),
	}
}

func classifyConnectCode(code string) error {
	switch code {
	case "invalid_argument", "failed_precondition":
		return ErrInvalidArgument
	case "unauthenticated", "permission_denied":
		return ErrUnauthorized
	case "not_found":
		return ErrNotFound
	case "already_exists", "aborted":
		return ErrConflict
	case "resource_exhausted":
		return ErrRateLimited
	default:
		return nil
	}
}

func connectCodeToHTTPStatus(code string) int {
	switch code {
	case "invalid_argument":
		return http.StatusBadRequest
	case "unauthenticated":
		return http.StatusUnauthorized
	case "permission_denied":
		return http.StatusForbidden
	case "not_found":
		return http.StatusNotFound
	case "already_exists", "aborted":
		return http.StatusConflict
	case "resource_exhausted":
		return http.StatusTooManyRequests
	default:
		return http.StatusBadGateway
	}
}
