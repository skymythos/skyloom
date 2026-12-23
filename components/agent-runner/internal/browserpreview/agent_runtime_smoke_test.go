//go:build browser_preview_smoke

package browserpreview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

// TestAgentBrowserRuntimeSmoke 在隔离 Runtime 中验证 Service 和真实 Driver；MCP 入口另行验证。
func TestAgentBrowserRuntimeSmoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	root := t.TempDir()
	driver, err := runtimefeature.NewBrowserDriver(filepath.Join(root, "cache"))
	if err != nil || !driver.Installed() {
		t.Fatalf("预装浏览器不可用: %v", err)
	}
	agentReady := make(chan struct{})
	agentDone := make(chan error, 1)
	agentCtx, stopAgent := context.WithCancel(ctx)
	go func() { agentDone <- driver.Run(agentCtx, "headless", func() { close(agentReady) }) }()
	select {
	case <-agentReady:
	case err := <-agentDone:
		t.Fatalf("Agent 浏览器启动失败: %v", err)
	case <-ctx.Done():
		stopAgent()
		<-agentDone
		t.Fatal(ctx.Err())
	}
	defer func() { stopAgent(); <-agentDone }()
	agentEndpoint := smokeEndpoint(t, filepath.Join(root, "cache", "connection.json"))
	previewRoot := filepath.Join(root, "preview")
	service, err := New(Config{Context: ctx, Driver: &Engine{Cache: driver, Root: previewRoot}, ReconnectGrace: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var hits atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/background" {
			_, _ = w.Write([]byte(`<!doctype html><title>后台标签</title><p>后台</p>`))
			return
		}
		if r.URL.Path == "/click" {
			hits.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>运行时验收</title><button id="action" style="position:absolute;left:150px;top:100px;width:180px;height:50px" onclick="this.textContent='已点击';fetch('/click')">提交</button><input id="unicode" aria-label="姓名" style="position:absolute;left:150px;top:180px">`))
	}))
	defer fixture.Close()
	apply := func(action string) {
		t.Helper()
		status := service.Status()
		command := runnerv1.BrowserPreviewCommand{Action: action, OperationID: action, ExpectedRevision: status.Revision, SessionID: status.SessionID}
		if action == "start" || action == "agent-enable" {
			command.WorkspaceID, command.ConversationID = "smoke-workspace", "smoke-conversation"
		}
		if _, err := service.Apply(ctx, command); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	apply("start")
	waitSmoke(t, ctx, func() bool { return service.Status().State == "running" }, "预览启动")
	use := func(input sessiontools.BrowserInput) sessiontools.BrowserResult {
		t.Helper()
		result, err := service.UseBrowser(ctx, "smoke-workspace", "smoke-conversation", input)
		if err != nil {
			t.Fatalf("%s: %v", input.Action, err)
		}
		return result
	}
	status := service.Status()
	_, err = service.Apply(ctx, runnerv1.BrowserPreviewCommand{Action: "navigate", OperationID: "navigate-before-enable", ExpectedRevision: status.Revision, SessionID: status.SessionID, URL: fixture.URL})
	if err != nil {
		t.Fatalf("人工导航: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(previewRoot, "session-*", "connection.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("预览连接文件: %v %v", matches, err)
	}
	previewEndpoint := smokeEndpoint(t, matches[0])
	if agentEndpoint == previewEndpoint {
		t.Fatal("预览和 Agent 共用了 Chrome")
	}
	service.mu.Lock()
	viewURL := service.current.runtime.ViewURL
	service.mu.Unlock()
	script := os.Getenv("FUSION_BROWSER_AGENT_SMOKE_SCRIPT")
	if script == "" {
		script = "/browser-agent-smoke.mjs"
	}
	evidence := os.Getenv("FUSION_BROWSER_SMOKE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	helper := exec.CommandContext(ctx, "node", script, agentEndpoint, previewEndpoint, viewURL, evidence)
	var stderr bytes.Buffer
	helper.Stderr = &stderr
	stdin, err := helper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill(); _ = helper.Wait() }()
	events := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			events <- scanner.Text()
		}
		close(events)
	}()
	awaitEvent := func(expected string) {
		t.Helper()
		select {
		case event := <-events:
			if event != expected {
				t.Fatalf("期望 %s，实际 %q: %s", expected, event, stderr.String())
			}
		case <-ctx.Done():
			t.Fatalf("等待 %s: %v %s", expected, ctx.Err(), stderr.String())
		}
	}
	awaitEvent("VIEW_READY")
	send := func(command string) {
		t.Helper()
		if _, err := fmt.Fprintln(stdin, command); err != nil {
			t.Fatal(err)
		}
	}
	send("baseline")
	awaitEvent("BASELINE_CLICKED")
	waitSmoke(t, ctx, func() bool { return hits.Load() == 1 }, "授权前旧画面鼠标点击")
	send("tabs")
	awaitEvent("TABS_READY")
	apply("agent-enable")
	release := service.HoldAgent("smoke-workspace", "smoke-conversation")
	defer release()
	observed := use(sessiontools.BrowserInput{Action: "observe"})
	if observed.Title != "运行时验收" {
		t.Fatalf("观察切换到后台标签: %q", observed.Title)
	}
	shot := use(sessiontools.BrowserInput{Action: "screenshot"})
	if shot.Title != "运行时验收" || shot.Screenshot == "" {
		t.Fatalf("截图切换到后台标签或无截图: %q", shot.Title)
	}
	send("tabs-check")
	awaitEvent("TABS_PRESERVED")
	if result := use(sessiontools.BrowserInput{Action: "navigate", URL: fixture.URL}); !strings.Contains(result.Snapshot, "提交") {
		t.Fatalf("导航快照不符: %q", result.Snapshot)
	}
	use(sessiontools.BrowserInput{Action: "type", Role: "textbox", Name: "姓名", Text: "中文输入🙂"})
	send("attempt")
	awaitEvent("ATTEMPTED")
	time.Sleep(700 * time.Millisecond)
	if hits.Load() != 1 {
		t.Fatalf("Agent 控制期间旧画面仍可点击: %d", hits.Load())
	}
	send("capture")
	clickDone := make(chan error, 1)
	go func() {
		_, err := service.UseBrowser(ctx, "smoke-workspace", "smoke-conversation", sessiontools.BrowserInput{Action: "click", Selector: "#action"})
		clickDone <- err
	}()
	awaitEvent("CLICK_CAPTURED")
	if err := <-clickDone; err != nil {
		t.Fatal(err)
	}
	waitSmoke(t, ctx, func() bool { return hits.Load() == 2 }, "Agent HTTP 点击")
	apply("agent-disable")
	if _, err := service.UseBrowser(ctx, "smoke-workspace", "smoke-conversation", sessiontools.BrowserInput{Action: "observe"}); !errors.Is(err, ErrAgentControl) {
		t.Fatalf("人工接管后未拒绝: %v", err)
	}
	send("restore")
	awaitEvent("RESTORE_CLICKED")
	waitSmoke(t, ctx, func() bool { return hits.Load() == 3 }, "接管后同一旧画面鼠标点击")
	apply("stop")
	waitSmoke(t, ctx, func() bool { return service.Status().State == "stopped" }, "预览停止")
	if _, err := fmt.Fprintln(stdin, "check"); err != nil {
		t.Fatal(err)
	}
	awaitEvent("AGENT_PRESERVED")
	if entries, err := os.ReadDir(previewRoot); err != nil || len(entries) != 0 {
		t.Fatalf("预览未回收: %v %v", entries, err)
	}
	t.Logf("Runtime Driver 与 noVNC 联合验收通过，证据: %s/agent-novnc-click.png；不覆盖 MCP", evidence)
}

func smokeEndpoint(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value struct {
		WSEndpoint string `json:"wsEndpoint"`
	}
	if err := json.Unmarshal(data, &value); err != nil || value.WSEndpoint == "" {
		t.Fatalf("连接文件无效: %v", err)
	}
	return value.WSEndpoint
}

func waitSmoke(t *testing.T, ctx context.Context, ready func() bool, name string) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("%s: %v", name, ctx.Err())
		}
	}
}
