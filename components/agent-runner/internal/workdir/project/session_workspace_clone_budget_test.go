package project

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func TestCloneHandlerAllowsSilentRemoteWithOnlyTotalBudget(t *testing.T) {
	repository := createHTTPGitFixture(t)
	files := http.FileServer(http.Dir(repository))
	for _, legacyIdle := range []string{"", "10ms", "invalid"} {
		t.Run("legacy idle="+legacyIdle, func(t *testing.T) {
			t.Setenv(clonebudget.TimeoutEnvironment, "10s")
			t.Setenv("FUSION_GIT_CLONE_IDLE_TIMEOUT", legacyIdle)
			var once sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// 用缩短的等待模拟远端打包期间没有可打印进度，遗留静默配置不得误杀。
				once.Do(func() { time.Sleep(250 * time.Millisecond) })
				files.ServeHTTP(w, r)
			}))
			defer server.Close()
			root := t.TempDir()
			handler := newSessionWorkspaceHandler(root, "user-1")
			prepareSessionWorkspace(t, handler)
			request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=job-silent")
			request.Body = io.NopCloser(jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/fixture.git","branch":"main"}`))
			request.Header.Set(clonebudget.TimeoutHeader, "10s")
			request.Header.Set("X-Fusion-Git-Clone-Idle-Timeout", legacyIdle)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("silent clone status=%d body=%s", response.Code, response.Body.String())
			}
			checkout := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "fixture")
			if content, err := os.ReadFile(filepath.Join(checkout, "README.md")); err != nil || string(content) != "fixture\n" {
				t.Fatalf("silent clone content=%q err=%v", content, err)
			}
		})
	}
}

func TestCloneHandlerBudgetFailureCleansOwnedDirectoryAndProgress(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		total  time.Duration
		cancel bool
		reason string
	}{
		{name: "total", total: 100 * time.Millisecond, reason: "hard_timeout"},
		{name: "parent", total: time.Minute, cancel: true, reason: "parent_cancelled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			started := make(chan struct{})
			var once sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
				once.Do(func() { close(started) })
				<-request.Context().Done()
			}))
			t.Cleanup(server.Close)
			root := t.TempDir()
			handler := newSessionWorkspaceHandler(root, "user-1").(*sessionWorkspaceHandler)
			handler.cloneTimeout = test.total
			var logged bytes.Buffer
			handler.cloneLogger = slog.New(slog.NewJSONHandler(&logged, nil))
			prepareSessionWorkspace(t, handler)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=job-budget")
			request.Body = io.NopCloser(jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/repo.git"}`))
			request = request.WithContext(parent)
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				result <- response
			}()
			// 总预算可能在 Git 连接远端前耗尽；只有父取消需要确认克隆已开始。
			if test.cancel {
				select {
				case <-started:
				case <-time.After(10 * time.Second):
					t.Fatal("clone never requested remote")
				}
				cancel()
			}
			select {
			case response := <-result:
				if response.Code != http.StatusGatewayTimeout {
					t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
				}
			case <-time.After(10 * time.Second):
				t.Fatal("clone did not stop after budget ended")
			}
			var event map[string]any
			if err := json.Unmarshal(logged.Bytes(), &event); err != nil || event["cloneId"] != "job-budget" || event["reason"] != test.reason || event["exitCode"] == nil || event["durationMs"] == nil {
				t.Fatalf("clone exit event = %s, err = %v", logged.String(), err)
			}
			if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "repo")); !os.IsNotExist(err) {
				t.Fatalf("owned clone directory remained: %v", err)
			}
			list := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, list)
			if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "job-budget") {
				t.Fatalf("progress remained: status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestCloneRequestTimeoutUsesFrozenLongBudget(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "15m")
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Header.Set(clonebudget.TimeoutHeader, "45m")
	timeout, err := (&sessionWorkspaceHandler{}).cloneRequestTimeout(request)
	if err != nil || timeout != 45*time.Minute {
		t.Fatalf("timeout=%s err=%v", timeout, err)
	}
}
