package managed

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestRunSandboxCommandAutoCreatesMissingWorkDir(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	created := false
	var calls []e2bclient.ProcessConfig

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/process.Process/Start" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req e2bclient.StartProcessRequest
		if len(raw) > 5 {
			_ = json.Unmarshal(raw[5:], &req)
		}
		mu.Lock()
		calls = append(calls, req.Process)
		dirReady := created
		if req.Process.Cmd == "mkdir" {
			created = true
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)
		if req.Process.Cmd != "mkdir" && !dirReady {
			writeConnectEndErr(w, "invalid_argument", "cwd '/workspace/run' does not exist")
			return
		}
		writeConnectEvent(w, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}}})
		writeConnectEvent(w, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
		writeConnectRawFrame(w, 0x02, []byte(`{}`))
	}))
	defer srv.Close()

	cli, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	out, _, code, err := RunSandboxCommand(t.Context(), cli, e2bclient.EnvdTarget{DirectURL: srv.URL}, "/workspace/run", nil, "echo", "ok")
	if err != nil || code != 0 || out != "ok\n" {
		t.Fatalf("RunSandboxCommand() = out=%q code=%d err=%v", out, code, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 || calls[1].Cmd != "mkdir" || calls[1].Cwd != "/tmp" {
		t.Fatalf("expected [cmd(missing), mkdir(-p /workspace/run), cmd(retry)], got %+v", calls)
	}
}

func writeConnectEvent(w http.ResponseWriter, payload map[string]any) {
	raw, _ := json.Marshal(payload)
	writeConnectRawFrame(w, 0x00, raw)
}

func writeConnectEndErr(w http.ResponseWriter, code, msg string) {
	raw, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	writeConnectRawFrame(w, 0x02, raw)
}

func writeConnectRawFrame(w http.ResponseWriter, flags byte, payload []byte) {
	var hdr [5]byte
	hdr[0] = flags
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	_, _ = w.Write(hdr[:])
	_, _ = w.Write(payload)
}
