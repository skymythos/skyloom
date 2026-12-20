package e2bclient_test

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func jsonUnmarshalStrict(raw []byte, dst any) error {
	return json.Unmarshal(raw, dst)
}

func TestEnvdProcessStreamAndACPStdioConn(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var stdinLog []string
	var lastSignal string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Access-Token") != "envd-tok" {
			writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "bad envd token"})
			return
		}
		switch r.URL.Path {
		case "/process.Process/Start":
			writeProcessFrames(t, w, []map[string]any{
				{"event": map[string]any{"start": map[string]any{"pid": 4242}}},
				{"event": map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}` + "\n")}}},
				{"event": map[string]any{"data": map[string]any{"stderr": []byte("debug-stderr")}}},
				{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}},
			}, "")
		case "/process.Process/Connect":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
			}
			if err := decodeConnectFramedJSON(r.Body, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !rejectConflictingSelector(t, w, req.Process) {
				return
			}
			writeProcessFrames(t, w, []map[string]any{
				{"event": map[string]any{"data": map[string]any{"stdout": []byte("resumed-frame\n")}}},
			}, "")
		case "/process.Process/SendInput":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
				Input   struct {
					Stdin []byte `json:"stdin"`
				} `json:"input"`
			}
			if err := decodeRequestJSON(r, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !rejectConflictingSelector(t, w, req.Process) {
				return
			}
			mu.Lock()
			stdinLog = append(stdinLog, string(req.Input.Stdin))
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case "/process.Process/SendSignal":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
				Signal  e2bclient.Signal          `json:"signal"`
			}
			if err := decodeRequestJSON(r, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !rejectConflictingSelector(t, w, req.Process) {
				return
			}
			mu.Lock()
			lastSignal = string(req.Signal)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case "/process.Process/ErrorEnd":
			writeProcessFrames(t, w, nil, "not_found")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Unary envd calls (SendProcessInput/SendProcessSignal) honor ControlTimeout, so keep enough margin under -race.
	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:         srv.URL,
		ControlTimeout: 1000 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	target := e2bclient.EnvdTarget{DirectURL: srv.URL, EnvdAccessToken: "envd-tok"}

	conn, err := client.OpenACPStdioConn(t.Context(), target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "/app/acp-stdio-shim", Args: []string{"--runtime", "claude"}},
		Tag:     "acp-stage-1",
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn: %v", err)
	}
	line, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("Read stdout: %v", err)
	}
	if !strings.Contains(string(line), `"ok":true`) {
		t.Fatalf("unexpected stdout read: %q", string(line))
	}
	endEvt, waitErr := conn.Wait()
	if waitErr != nil || endEvt == nil || !endEvt.Exited || endEvt.ExitCode != 0 {
		t.Fatalf("Wait result unexpected: end=%+v err=%v", endEvt, waitErr)
	}
	if conn.PID() != 4242 || string(conn.Stderr()) != "debug-stderr" {
		t.Fatalf("unexpected metadata: pid=%d stderr=%q", conn.PID(), string(conn.Stderr()))
	}

	// Write input using ReconnectACPStdioConn to cover ConnectProcess and SendInput.
	reconn, err := client.ReconnectACPStdioConn(t.Context(), target, e2bclient.ProcessSelector{Tag: "acp-stage-1"})
	if err != nil {
		t.Fatalf("ReconnectACPStdioConn: %v", err)
	}
	msg := "{\"jsonrpc\":\"2.0\",\"method\":\"ping\"}\n"
	n, err := reconn.Write([]byte(msg))
	if err != nil || n != len(msg) {
		t.Fatalf("Write stdin failed: n=%d err=%v", n, err)
	}
	resumed, err := io.ReadAll(reconn)
	if err != nil || string(resumed) != "resumed-frame\n" {
		t.Fatalf("unexpected resumed output: %q err=%v", string(resumed), err)
	}
	_ = reconn.Close()

	if err := client.SendProcessSignal(t.Context(), target, e2bclient.ProcessSelector{PID: 4242}, e2bclient.SignalSIGTERM); err != nil {
		t.Fatalf("SendProcessSignal: %v", err)
	}
	mu.Lock()
	gotStdin := append([]string(nil), stdinLog...)
	gotSignal := lastSignal
	mu.Unlock()
	if len(gotStdin) != 1 || gotStdin[0] != msg || gotSignal != string(e2bclient.SignalSIGTERM) {
		t.Fatalf("unexpected input/signal recorded: stdin=%v signal=%q", gotStdin, gotSignal)
	}
}

func TestConnectEndStreamErrorMapping(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeProcessFrames(t, w, nil, "not_found")
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	stream, err := client.ConnectProcess(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.ProcessSelector{PID: 99})
	if err != nil {
		t.Fatalf("ConnectProcess: %v", err)
	}
	defer stream.Close()

	if err := stream.Wait(); !errors.Is(err, e2bclient.ErrNotFound) {
		t.Fatalf("expected ErrNotFound from connect end-stream, got %v", err)
	}
}

func TestACPStdioConnCloseCancelsPendingWrite(t *testing.T) {
	t.Parallel()

	writeStarted := make(chan struct{})
	stopHandlers := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-stopHandlers:
			}
		case "/process.Process/SendInput":
			close(writeStarted)
			select {
			case <-r.Context().Done():
			case <-stopHandlers:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(stopHandlers)

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	conn, err := client.OpenACPStdioConn(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.StartProcessRequest{
		Tag:     "acp-cancel",
		Process: e2bclient.ProcessConfig{Cmd: "acp"},
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn: %v", err)
	}

	writeErrCh := make(chan error, 1)
	go func() {
		_, wErr := conn.Write([]byte("blocked-stdin"))
		writeErrCh <- wErr
	}()

	<-writeStarted
	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case wErr := <-writeErrCh:
		if wErr == nil {
			t.Fatal("expected Write to fail after Close cancelled writeCtx")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Write remained blocked after Conn.Close")
	}
}

func writeProcessFrames(t *testing.T, w http.ResponseWriter, events []map[string]any, errCode string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	for _, evt := range events {
		raw, err := json.Marshal(evt)
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		frame, err := e2bclient.EncodeConnectFrame(0x00, raw)
		if err != nil {
			t.Fatalf("EncodeConnectFrame: %v", err)
		}
		if _, err := w.Write(frame); err != nil {
			t.Fatalf("write frame: %v", err)
		}
	}
	var endPayload []byte
	if errCode != "" {
		endPayload, _ = json.Marshal(map[string]any{"error": map[string]string{"code": errCode, "message": "stream failure"}})
	} else {
		endPayload = []byte(`{}`)
	}
	var header [5]byte
	header[0] = 0x02
	binary.BigEndian.PutUint32(header[1:5], uint32(len(endPayload)))
	_, _ = w.Write(header[:])
	_, _ = w.Write(endPayload)
}

func TestEnvdBasicAuthAndFileUsernameResolution(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotAuth []string
	var gotFileUsers []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, ok := r.BasicAuth()
		if !ok {
			writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "no user specified"})
			return
		}
		mu.Lock()
		gotAuth = append(gotAuth, user)
		if r.URL.Path == "/files" {
			gotFileUsers = append(gotFileUsers, r.URL.Query().Get("username"))
		}
		mu.Unlock()
		switch r.URL.Path {
		case "/process.Process/Start":
			writeProcessFrames(t, w, []map[string]any{
				{"event": map[string]any{"start": map[string]any{"pid": 1}}},
				{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}},
			}, "")
		case "/files":
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, DefaultUser: "fusion"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	target := e2bclient.EnvdTarget{DirectURL: srv.URL}
	stream, err := client.StartProcess(t.Context(), target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "echo"},
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	for range stream.Events() {
	}
	if err := stream.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := client.ReadFile(t.Context(), target, "/tmp/x", ""); err != nil {
		t.Fatalf("ReadFile default user: %v", err)
	}
	if _, err := client.ReadFile(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL, Username: "custom"}, "/tmp/y", ""); err != nil {
		t.Fatalf("ReadFile target user: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if strings.Join(gotAuth, ",") != "fusion,fusion,custom" {
		t.Fatalf("basic auth users = %v", gotAuth)
	}
	if strings.Join(gotFileUsers, ",") != "fusion,custom" {
		t.Fatalf("file query users = %v", gotFileUsers)
	}
}

func TestProcessSelectorOneofNormalizationAndUnaryErrors(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var inputSelectors []e2bclient.ProcessSelector
	var signalSelectors []e2bclient.ProcessSelector
	startAck := make(chan struct{})
	stopHandlers := make(chan struct{})
	defer close(stopHandlers)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			raw, _ := json.Marshal(map[string]any{"event": map[string]any{"start": map[string]any{"pid": 4242}}})
			frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
			_, _ = w.Write(frame)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-startAck:
			case <-r.Context().Done():
			case <-stopHandlers:
			}
		case "/process.Process/SendInput":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
			}
			if err := decodeRequestJSON(r, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !rejectConflictingSelector(t, w, req.Process) {
				return
			}
			if req.Process.Tag == "force-unary-error" {
				writeJSON(t, w, http.StatusBadRequest, map[string]string{
					"code":    "invalid_argument",
					"message": "oneof process.ProcessSelector.selector is already set",
				})
				return
			}
			mu.Lock()
			inputSelectors = append(inputSelectors, req.Process)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case "/process.Process/SendSignal":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
			}
			if err := decodeRequestJSON(r, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !rejectConflictingSelector(t, w, req.Process) {
				return
			}
			mu.Lock()
			signalSelectors = append(signalSelectors, req.Process)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	target := e2bclient.EnvdTarget{DirectURL: srv.URL}

	conn, err := client.OpenACPStdioConn(t.Context(), target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "/app/fusion-acp-stdio-shim"},
		Tag:     "acp-oneof",
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn: %v", err)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for conn.PID() == 0 {
		select {
		case <-deadline.C:
			goto donePID
		case <-ticker.C:
		}
	}
donePID:
	if conn.PID() != 4242 {
		t.Fatalf("expected started pid 4242, got %d", conn.PID())
	}
	if _, err := conn.Write([]byte("hello\n")); err != nil {
		t.Fatalf("conn.Write after PID known: %v", err)
	}
	close(startAck)
	_ = conn.Close()

	if err := client.SendProcessInput(t.Context(), target, e2bclient.ProcessSelector{PID: 4242, Tag: "both"}, []byte("x")); err != nil {
		t.Fatalf("SendProcessInput normalize: %v", err)
	}
	if err := client.SendProcessSignal(t.Context(), target, e2bclient.ProcessSelector{PID: 4242, Tag: "both"}, e2bclient.SignalSIGTERM); err != nil {
		t.Fatalf("SendProcessSignal normalize: %v", err)
	}

	err = client.SendProcessInput(t.Context(), target, e2bclient.ProcessSelector{Tag: "force-unary-error"}, []byte("y"))
	var apiErr *e2bclient.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != "invalid_argument" || !strings.Contains(apiErr.Message, "oneof") {
		t.Fatalf("expected preserved APIError details, got %#v (%v)", apiErr, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(inputSelectors) != 2 || inputSelectors[0] != (e2bclient.ProcessSelector{PID: 4242}) || inputSelectors[1] != (e2bclient.ProcessSelector{PID: 4242}) {
		t.Fatalf("unexpected normalized input selectors: %+v", inputSelectors)
	}
	if len(signalSelectors) != 1 || signalSelectors[0] != (e2bclient.ProcessSelector{PID: 4242}) {
		t.Fatalf("unexpected normalized signal selectors: %+v", signalSelectors)
	}
}

func rejectConflictingSelector(t *testing.T, w http.ResponseWriter, sel e2bclient.ProcessSelector) bool {
	t.Helper()
	if sel.PID != 0 && sel.Tag != "" {
		writeJSON(t, w, http.StatusBadRequest, map[string]string{
			"code":    "invalid_argument",
			"message": "oneof process.ProcessSelector.selector is already set",
		})
		return false
	}
	return true
}

func decodeConnectFramedJSON(r io.Reader, dst any) error {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[1:5])
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return err
	}
	return jsonUnmarshalStrict(payload, dst)
}

func TestACPStdioConnRetriesTransientNotFoundDuringProcessStartup(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var attempts int
	var seenSelectors []e2bclient.ProcessSelector
	startStreamReady := make(chan struct{})
	releaseStart := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-startStreamReady
			raw, _ := json.Marshal(map[string]any{"event": map[string]any{"start": map[string]any{"pid": 777}}})
			frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
			_, _ = w.Write(frame)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-releaseStart
		case "/process.Process/SendInput":
			var req struct {
				Process e2bclient.ProcessSelector `json:"process"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			attempts++
			cur := attempts
			seenSelectors = append(seenSelectors, req.Process)
			mu.Unlock()
			if cur <= 2 {
				if cur == 2 {
					close(startStreamReady)
				}
				writeJSON(t, w, http.StatusNotFound, map[string]string{
					"code":    "not_found",
					"message": "process with tag acp-startup-race not found",
				})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(releaseStart)

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	conn, err := client.OpenACPStdioConn(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.StartProcessRequest{
		Tag:     "acp-startup-race",
		Process: e2bclient.ProcessConfig{Cmd: "acp"},
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write([]byte("hello\n")); err != nil {
		t.Fatalf("Write after startup race failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts < 3 {
		t.Fatalf("expected >= 3 SendInput attempts, got %d", attempts)
	}
	if seenSelectors[0].Tag != "acp-startup-race" || seenSelectors[len(seenSelectors)-1].PID != 777 {
		t.Fatalf("expected initial tag then PID=777 selector, got %+v", seenSelectors)
	}
}

func TestACPStdioConnWriteSurfacesStartProcessError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			writeProcessFrames(t, w, nil, "invalid_argument")
		case "/process.Process/SendInput":
			writeJSON(t, w, http.StatusNotFound, map[string]string{
				"code":    "not_found",
				"message": "process with tag acp-bad-cwd not found",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	conn, err := client.OpenACPStdioConn(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.StartProcessRequest{
		Tag:     "acp-bad-cwd",
		Process: e2bclient.ProcessConfig{Cmd: "acp", Cwd: "/workspace/missing"},
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	_, writeErr := conn.Write([]byte("hello\n"))
	if writeErr == nil {
		t.Fatal("expected Write to fail when StartProcess ended with invalid_argument")
	}
	if !strings.Contains(writeErr.Error(), "invalid_argument") {
		t.Fatalf("Write error = %v, want underlying invalid_argument stream error", writeErr)
	}
}
