package project

import (
	"bufio"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func cloneProxyHeaders(address string) http.Header {
	return http.Header{"X-Fusion-Clone-Proxy-Address": []string{address}, "X-Fusion-Clone-Proxy-Username": []string{"clone-lease"}, "X-Fusion-Clone-Proxy-Token": []string{"short-lived-proxy-secret"}}
}

func TestSessionCloneUsesTransientProxyWithoutPersistingCredentials(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	var count atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("clone-lease:short-lived-proxy-secret")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="clone"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.URL.Host != "git-unresolvable.invalid" {
			t.Error("wrong proxy target")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		count.Add(1)
		http.FileServer(http.Dir(repository)).ServeHTTP(w, r)
	}))
	defer proxy.Close()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	body := `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"http://git-unresolvable.invalid/fixture.git","branch":"main"}`
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone")
	request.Body = io.NopCloser(strings.NewReader(body))
	for key, values := range cloneProxyHeaders(proxy.URL) {
		request.Header[key] = values
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || count.Load() == 0 {
		t.Fatalf("clone did not use authenticated proxy: status=%d body=%s count=%d", recorder.Code, recorder.Body.String(), count.Load())
	}
	checkout := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "fixture")
	config, err := os.ReadFile(filepath.Join(checkout, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "short-lived-proxy-secret") || strings.Contains(string(config), proxy.URL) {
		t.Fatal("proxy credentials persisted")
	}
	if _, err := os.Stat(filepath.Join(checkout, "README.md")); err != nil {
		t.Fatal("checkout incomplete")
	}
}

func TestConfigureCloneProxyOverridesInheritedControlsAndKeepsArgvClean(t *testing.T) {
	t.Parallel()
	command := exec.Command("git", "clone", "https://git.example/repo.git")
	command.Env = append(cloneEnvironment("", "", "/tmp/askpass"), "HTTPS_PROXY=http://wrong", "no_proxy=*", "ALL_PROXY=http://wrong")
	if err := configureCloneProxy(command, cloneProxyHeaders("http://proxy.internal:8082")); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(command.Env, "\n")
	if strings.Contains(joined, "wrong") || strings.Contains(joined, "no_proxy=*") {
		t.Fatal("inherited proxy bypass remains")
	}
	if strings.Contains(strings.Join(command.Args, " "), "short-lived-proxy-secret") {
		t.Fatal("secret added to argv")
	}
	if !strings.Contains(joined, "http_proxy=http://clone-lease:") || !strings.Contains(joined, "-oStrictHostKeyChecking=yes") || !strings.Contains(joined, "git-proxy-connect %h %p") {
		t.Fatal("missing scoped HTTP/SSH proxy")
	}
	for _, address := range []string{"https://proxy.internal:8082", "http://user:pass@proxy.internal:8082", "http://proxy.internal:8082/path", "http://proxy.internal:8082?secret=x"} {
		if configureCloneProxy(command, cloneProxyHeaders(address)) == nil {
			t.Fatal("invalid proxy accepted")
		}
	}
}

func TestSessionCloneAdvertisesCapabilityOnlyAfterAuthorization(t *testing.T) {
	t.Parallel()
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	request := authenticatedWorkspaceRequest(http.MethodOptions, "/internal/v1/session-workspaces/clone")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || recorder.Header().Get("X-Fusion-Runtime-Capabilities") != "session-clone-egress-v1" {
		t.Fatal("missing clone capability")
	}
	request.Header.Del("X-Forwarded-User")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatal("unauthorized capability accepted")
	}
}

func TestCloneSSHProxyHelperProcess(t *testing.T) {
	if os.Getenv("FUSION_TEST_CLONE_PROXY_HELPER") != "1" {
		return
	}
	if err := RunCloneProxyConnect(t.Context(), "git.example", 22); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestCloneSSHProxyConnectPreservesBufferedTunnelBytes(t *testing.T) {
	var authenticated atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "git.example:22" || r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("lease:secret")) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		authenticated.Store(true)
		connection, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer connection.Close()
		_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\nSSH-2.0-fixture\r\n")
		_ = buffer.Flush()
		line, _ := bufio.NewReader(buffer).ReadString('\n')
		if line != "client-data\n" {
			t.Error("helper did not forward stdin")
		}
	}))
	defer proxy.Close()
	parsed, _ := url.Parse(proxy.URL)
	parsed.User = url.UserPassword("lease", "secret")
	command := exec.Command(os.Args[0], "-test.run=^TestCloneSSHProxyHelperProcess$")
	command.Env = append(os.Environ(), "FUSION_TEST_CLONE_PROXY_HELPER=1", cloneProxyEnvironment+"="+parsed.String())
	command.Stdin = strings.NewReader("client-data\n")
	output, err := command.Output()
	if err != nil || !authenticated.Load() || string(output) != "SSH-2.0-fixture\r\n" {
		t.Fatalf("SSH tunnel failed: err=%v authenticated=%v", err, authenticated.Load())
	}
}
