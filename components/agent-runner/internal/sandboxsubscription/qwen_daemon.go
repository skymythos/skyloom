package sandboxsubscription

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var errQwenExpired = errors.New("Qwen subscription credentials expired")

var errQwenDaemon = errors.New("Qwen Code subscription service unavailable")

// The bearer belongs only to the private loopback daemon. The official process
// owns the user's OAuth session and never sends its tokens to this client.
type qwenDaemon struct {
	bearer     string
	port       int
	client     *http.Client
	cancel     context.CancelFunc
	process    *os.Process
	done       <-chan struct{}
	runtimeDir string
}

func randomID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func startQwenDaemon(ctx context.Context, profile string) (*qwenDaemon, error) {
	runtimeDir, err := os.MkdirTemp(profile, "daemon-")
	if err != nil {
		return nil, errQwenDaemon
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(runtimeDir)
		}
	}()
	bearer, err := randomID()
	if err != nil {
		return nil, errQwenDaemon
	}
	workspace := filepath.Join(runtimeDir, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		return nil, errQwenDaemon
	}
	lifetime, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(lifetime, "/usr/local/bin/qwen", "serve", "--hostname", "127.0.0.1", "--port", "0", "--require-auth", "--no-web")
	processgroup.ConfigureCancellation(cmd)
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + profile, "QWEN_HOME=" + filepath.Join(profile, "qwen"), "QWEN_RUNTIME_DIR=" + runtimeDir, "QWEN_SERVER_TOKEN=" + bearer}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, errQwenDaemon
	}
	done := make(chan struct{})
	go safego.Run("sandboxsubscription.qwen_daemon_wait", func() { _ = cmd.Wait(); _ = os.RemoveAll(runtimeDir); close(done) })
	d := &qwenDaemon{bearer: bearer, cancel: cancel, done: done, process: cmd.Process}
	d.runtimeDir = runtimeDir
	started = true
	return d, nil
}

func (d *qwenDaemon) waitReady(ctx context.Context) error {
	if d.runtimeDir == "" {
		return nil
	}
	port, err := waitQwenDaemon(ctx, d.runtimeDir, d.process.Pid, d.done)
	if err != nil {
		return err
	}
	d.port = port
	d.client = qwenHTTPClient(port)
	return nil
}

func waitQwenDaemon(ctx context.Context, runtimeDir string, pid int, done <-chan struct{}) (int, error) {
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	ready, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	for {
		select {
		case <-ready.Done():
			return 0, errQwenDaemon
		case <-done:
			return 0, errQwenDaemon
		case <-ticker.C:
			if port := qwenDaemonPort(runtimeDir, pid); port != 0 {
				return port, nil
			}
		}
	}
}

type qwenDaemonRecord struct {
	PID, Port      int
	Hostname, Auth string
	RequireAuth    bool
}

func validQwenDaemonRecord(record qwenDaemonRecord, pid int) bool {
	return record.PID == pid && record.Hostname == "127.0.0.1" && record.Auth == "bearer" && record.RequireAuth && record.Port > 0 && record.Port <= 65535
}

func qwenDaemonPort(runtimeDir string, pid int) int {
	root, err := os.OpenRoot(runtimeDir)
	if err != nil {
		return 0
	}
	defer func() { _ = root.Close() }()
	files, _ := filepath.Glob(filepath.Join(runtimeDir, "daemon", "daemon-*.json"))
	for _, file := range files {
		var record qwenDaemonRecord
		f, err := root.Open(filepath.Join("daemon", filepath.Base(file)))
		if err != nil {
			continue
		}
		err = decodeQwenJSON(f, &record)
		_ = f.Close()
		if err == nil && validQwenDaemonRecord(record, pid) {
			return record.Port
		}
	}
	return 0
}

func qwenHTTPClient(port int) *http.Client {
	client := safehttp.NewDirect(20 * time.Second)
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		}
	}
	return client
}

func decodeQwenJSON(r io.Reader, target any) error {
	const limit = 32 << 10
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, target) != nil {
		return errQwenDaemon
	}
	return nil
}

func (d *qwenDaemon) close() {
	if d.cancel != nil {
		// The official signal handler also drains ACP children in their own
		// process groups. Force group cancellation only if graceful exit stalls.
		_ = d.process.Signal(os.Interrupt)
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-d.done:
		case <-timer.C:
		}
		timer.Stop()
		d.cancel()
		<-d.done
	}
	if d.client != nil {
		d.client.CloseIdleConnections()
	}
}

func (d *qwenDaemon) request(ctx context.Context, method, route string, target any) error {
	var body io.Reader
	if method == http.MethodPost {
		body = bytes.NewBufferString("{}")
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+route, body)
	if err != nil {
		return errQwenDaemon
	}
	req.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(d.port))
	req.Header.Set("Authorization", "Bearer "+d.bearer)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return errQwenDaemon
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return qwenResponseError(resp)
	}
	if target == nil {
		return nil
	}
	return decodeQwenJSON(resp.Body, target)
}

func qwenResponseError(resp *http.Response) error {
	var failure struct{ Code, ErrorStage string }
	if decodeQwenJSON(resp.Body, &failure) == nil &&
		(failure.ErrorStage == "refresh" && failure.Code == "invalid_grant" ||
			failure.Code == "invalid_token" && resp.StatusCode == http.StatusUnauthorized) {
		return errQwenExpired
	}
	return qwenHTTPStatus(resp.StatusCode)
}

type qwenHTTPStatus int

func (s qwenHTTPStatus) Error() string {
	return "Qwen Code subscription service returned HTTP " + strconv.Itoa(int(s))
}
func isQwenHTTPStatus(err error, code int) bool {
	var status qwenHTTPStatus
	return errors.As(err, &status) && int(status) == code
}
