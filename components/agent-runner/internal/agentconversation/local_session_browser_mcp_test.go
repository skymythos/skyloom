package agentconversation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/metadata"
)

type browserProbe struct {
	workspace, conversation string
	calls, holds, releases  atomic.Int32
	deny                    bool
}

func (b *browserProbe) HoldAgent(ws, conversation string) func() {
	b.workspace, b.conversation = ws, conversation
	b.holds.Add(1)
	return func() { b.releases.Add(1) }
}
func (b *browserProbe) UseBrowserAuthorized(ctx context.Context, ws, conversation string, input sessiontools.BrowserInput, authorize func(context.Context) error) (sessiontools.BrowserResult, error) {
	if err := authorize(ctx); err != nil {
		return sessiontools.BrowserResult{}, err
	}
	b.calls.Add(1)
	if b.deny || ws != b.workspace || conversation != b.conversation || ctx.Err() != nil {
		return sessiontools.BrowserResult{}, errors.New("denied")
	}
	return sessiontools.BrowserResult{Action: input.Action, URL: "https://example.test", Snapshot: "visible", Screenshot: base64.StdEncoding.EncodeToString([]byte("image")), MIMEType: "image/png"}, nil
}

func TestBrowserMCPBindingAuthorizationAndCleanup(t *testing.T) {
	t.Parallel()
	_, server, run, allowed := localSessionToolFixture(t, false)
	browser := &browserProbe{}
	server.browser = browser
	run.SessionTools.Version = native.SessionToolsBrowserVersion
	run.SessionTools.Tools = []string{native.SessionToolBrowser}
	ctx, cancel := context.WithCancel(t.Context())
	request, closeTools, err := server.openLocalSessionTools(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if len(request.MCPServers) != 1 || request.MCPServers[0].Name != "fusion-browser" || len(request.MCPServers[0].ReadOnlyTools) != 0 {
		t.Fatalf("unexpected endpoints: %+v", request.MCPServers)
	}
	client := sessionToolClient(t, request.MCPServers[0])
	out := callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe", "screenshot": true}, false)
	if len(out.Content) != 2 {
		t.Fatalf("content: %+v", out.Content)
	}
	img, ok := out.Content[1].(*mcp.ImageContent)
	if !ok || string(img.Data) != "image" || img.MIMEType != "image/png" {
		t.Fatalf("image: %#v", out.Content[1])
	}
	raw, _ := json.Marshal(out.StructuredContent)
	if strings.Contains(string(raw), base64.StdEncoding.EncodeToString([]byte("image"))) || !strings.Contains(string(raw), "visible") {
		t.Fatalf("text result: %s", raw)
	}
	if browser.workspace != run.WorkspaceID || browser.conversation != run.ConversationID || browser.holds.Load() != 1 {
		t.Fatal("scope not bound")
	}
	plain := callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe"}, false)
	if len(plain.Content) != 1 {
		t.Fatal("unexpected image for text-only call")
	}
	allowed.Store(false)
	callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe"}, true)
	if browser.calls.Load() != 2 {
		t.Fatal("revoked call reached browser")
	}
	allowed.Store(true)
	browser.deny = true
	out = callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe"}, true)
	if !strings.Contains(out.Content[0].(*mcp.TextContent).Text, "右侧浏览器") {
		t.Fatal("missing recovery guidance")
	}
	cancel()
	closeTools()
	closeTools()
	if browser.releases.Load() != 1 {
		t.Fatalf("release count %d", browser.releases.Load())
	}
}

func TestBrowserMCPUnavailableAndInvalidScope(t *testing.T) {
	t.Parallel()
	_, server, run, _ := localSessionToolFixture(t, false)
	run.SessionTools.Version = native.SessionToolsBrowserVersion
	run.SessionTools.Tools = []string{native.SessionToolBrowser}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	out := callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe"}, true)
	if !strings.Contains(out.Content[0].(*mcp.TextContent).Text, "右侧浏览器") {
		t.Fatal("missing unavailable guidance")
	}
	callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "navigate", "url": "file:///etc/passwd"}, true)
	browser := &browserProbe{}
	server.browser = browser
	run.ConversationID = "other"
	request, closeOther, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOther()
	client = sessionToolClient(t, request.MCPServers[0])
	callLocalSessionTool(t, client, native.SessionToolBrowser, map[string]any{"action": "observe"}, true)
	if browser.calls.Load() != 0 {
		t.Fatal("cross-conversation call reached browser")
	}
}

func TestBrowserCapabilityAdvertisedOnlyWhenConfigured(t *testing.T) {
	t.Parallel()
	server := &Server{store: openTest(t), generation: 7, browser: &browserProbe{}}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: api.OperationSessionToolsCapabilities, WorkspaceID: "workspace"})
	var caps api.SessionToolsCapabilities
	if err != nil || json.Unmarshal(response.Data, &caps) != nil || len(caps.Versions) != 4 || caps.Versions[3] != native.SessionToolsBrowserVersion {
		t.Fatalf("capabilities: %+v %v", response, err)
	}
}

type blockingBrowser struct{ entered, stopped chan struct{} }

func (b *blockingBrowser) HoldAgent(string, string) func() { return func() {} }
func (b *blockingBrowser) UseBrowserAuthorized(ctx context.Context, _, _ string, _ sessiontools.BrowserInput, authorize func(context.Context) error) (sessiontools.BrowserResult, error) {
	if err := authorize(ctx); err != nil {
		return sessiontools.BrowserResult{}, err
	}
	close(b.entered)
	<-ctx.Done()
	close(b.stopped)
	return sessiontools.BrowserResult{}, ctx.Err()
}

func TestBrowserMCPPropagatesTurnCancellation(t *testing.T) {
	t.Parallel()
	_, server, run, _ := localSessionToolFixture(t, false)
	browser := &blockingBrowser{entered: make(chan struct{}), stopped: make(chan struct{})}
	server.browser = browser
	run.SessionTools.Version = native.SessionToolsBrowserVersion
	run.SessionTools.Tools = []string{native.SessionToolBrowser}
	ctx, cancel := context.WithCancel(t.Context())
	request, closeTools, err := server.openLocalSessionTools(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = client.CallTool(t.Context(), &mcp.CallToolParams{Name: native.SessionToolBrowser, Arguments: map[string]any{"action": "observe"}})
	}()
	select {
	case <-browser.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("browser call did not start")
	}
	cancel()
	select {
	case <-browser.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("browser call did not stop")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("MCP call did not finish")
	}
}

type queuedBrowser struct {
	queued, release chan struct{}
	calls           atomic.Int32
}

func (*queuedBrowser) HoldAgent(string, string) func() { return func() {} }
func (b *queuedBrowser) UseBrowserAuthorized(ctx context.Context, _, _ string, input sessiontools.BrowserInput, authorize func(context.Context) error) (sessiontools.BrowserResult, error) {
	close(b.queued)
	select {
	case <-b.release:
	case <-ctx.Done():
		return sessiontools.BrowserResult{}, ctx.Err()
	}
	if err := authorize(ctx); err != nil {
		return sessiontools.BrowserResult{}, err
	}
	b.calls.Add(1)
	return sessiontools.BrowserResult{Action: input.Action}, nil
}
func TestBrowserMCPRechecksAuthorizationAfterQueue(t *testing.T) {
	t.Parallel()
	_, server, run, allowed := localSessionToolFixture(t, false)
	browser := &queuedBrowser{queued: make(chan struct{}), release: make(chan struct{})}
	server.browser = browser
	run.SessionTools.Version = native.SessionToolsBrowserVersion
	run.SessionTools.Tools = []string{native.SessionToolBrowser}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		result, _ := client.CallTool(t.Context(), &mcp.CallToolParams{Name: native.SessionToolBrowser, Arguments: map[string]any{"action": "observe"}})
		done <- result
	}()
	select {
	case <-browser.queued:
	case <-time.After(3 * time.Second):
		t.Fatal("call did not reach queue")
	}
	allowed.Store(false)
	close(browser.release)
	select {
	case result := <-done:
		if result == nil || !result.IsError {
			t.Fatalf("revoked call: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("call did not finish")
	}
	if browser.calls.Load() != 0 {
		t.Fatal("revoked queued action executed")
	}
}
