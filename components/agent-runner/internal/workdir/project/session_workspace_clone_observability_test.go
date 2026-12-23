package project

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloneTransferDisconnectReturnsNetworkError(t *testing.T) {
	for _, test := range []struct {
		name, stderr, reason string
	}{
		{"early_eof", "fatal: early EOF", "early_eof"},
		{"unexpected_disconnect", "fetch-pack: unexpected disconnect while reading sideband packet", "unexpected_disconnect"},
		{"curl_18", "error: RPC failed; curl 18 transfer closed with outstanding read data remaining", "unknown"},
		{"broken_pipe", "send-pack: write error: Broken pipe", "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			gitDir := t.TempDir()
			git := filepath.Join(gitDir, "git")
			if err := os.WriteFile(git, []byte("#!/bin/sh\nprintf '%s\\n' '"+test.stderr+"' >&2\nexit 128\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", gitDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			root := t.TempDir()
			handler := newSessionWorkspaceHandler(root, "user-1").(*sessionWorkspaceHandler)
			var logged bytes.Buffer
			handler.cloneLogger = slog.New(slog.NewJSONHandler(&logged, nil))
			prepareSessionWorkspace(t, handler)
			response := cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://example.test/repo.git"}`)
			if response.Code != http.StatusBadGateway || response.Body.String() != "{\"code\":\"network\"}\n" {
				t.Fatalf("status=%d, body=%s", response.Code, response.Body.String())
			}
			if !strings.Contains(logged.String(), `"reason":"`+test.reason+`"`) || strings.Contains(logged.String(), test.stderr) {
				t.Fatalf("unsafe or wrong clone event: %s", logged.String())
			}
			if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "repo")); !os.IsNotExist(err) {
				t.Fatalf("failed clone directory remains: %v", err)
			}
		})
	}
}

func TestSafeCloneExitReasonNeverReturnsGitText(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ output, want string }{
		{"error: RPC failed; curl 92 HTTP/2 stream 5 was not closed cleanly: CANCEL (err 8) https://private.example token=secret", "http2_stream_error"},
		{"error: HTTP/2 stream 1 was not closed cleanly", "http2_stream_error"},
		{"fatal: curl 56 OpenSSL SSL_read: Connection reset by peer token=secret", "connection_reset"},
		{"fatal: OpenSSL SSL_read: unexpected eof while reading token=secret", "tls_receive_error"},
		{"fatal: gnutls_recv error (-54): Error in the pull function.", "tls_receive_error"},
		{"fatal: early EOF https://private.example/repo.git token=secret", "early_eof"},
		{"fetch-pack: unexpected disconnect while reading sideband packet", "unexpected_disconnect"},
		{"fatal: index-pack failed", "pack_failed"},
		{"fatal: No space left on device", "disk_full"},
		{"fatal: Could not resolve host: private.example", "dns_failed"},
		{"fatal: Authentication failed for token=secret", "authentication"},
		{"fatal: private URL https://private.example/repo.git token=secret", "unknown"},
	} {
		if got := safeCloneExitReason(test.output); got != test.want || strings.Contains(got, "secret") || strings.Contains(got, "private") {
			t.Fatalf("reason for %q = %q, want %q", test.output, got, test.want)
		}
	}
}

func TestCloneExitLogsOneSanitizedEventAndNoSuccessEvent(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		failed bool
	}{
		{name: "failure", failed: true},
		{name: "success"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var source http.Handler
			if test.failed {
				source = http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
					http.Error(writer, "private-stderr-marker", http.StatusInternalServerError)
				})
			} else {
				source = http.FileServer(http.Dir(createHTTPGitFixture(t)))
			}
			server := httptest.NewServer(source)
			t.Cleanup(server.Close)
			handler := newSessionWorkspaceHandler(t.TempDir(), "user-1").(*sessionWorkspaceHandler)
			var logged bytes.Buffer
			handler.cloneLogger = slog.New(slog.NewJSONHandler(&logged, nil))
			prepareSessionWorkspace(t, handler)
			request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=job-observed")
			request.Body = io.NopCloser(jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/fixture.git","username":"alice","token":"private-credential-marker"}`))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if !test.failed {
				if response.Code != http.StatusOK || logged.Len() != 0 {
					t.Fatalf("success status=%d, log=%s", response.Code, logged.String())
				}
				return
			}
			if response.Code == http.StatusOK || strings.Count(logged.String(), "\n") != 1 {
				t.Fatalf("failure status=%d, log=%s", response.Code, logged.String())
			}
			var event map[string]any
			if err := json.Unmarshal(logged.Bytes(), &event); err != nil || event["cloneId"] != "job-observed" || event["exitCode"] == nil || event["durationMs"] == nil || event["reason"] == nil {
				t.Fatalf("event=%s, err=%v", logged.String(), err)
			}
			for _, forbidden := range []string{server.URL, "fixture.git", "private-credential-marker", "private-stderr-marker", "error"} {
				if strings.Contains(logged.String(), forbidden) {
					t.Fatalf("sensitive or raw text in log: %q", forbidden)
				}
			}
		})
	}
}
