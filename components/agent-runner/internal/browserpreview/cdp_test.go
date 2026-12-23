package browserpreview

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
)

type cdpFixture struct {
	mu    sync.Mutex
	calls []map[string]any
	focus bool
	fail  bool
}

func (f *cdpFixture) endpoint(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = connection.CloseNow() }()
		for {
			_, raw, err := connection.Read(r.Context())
			if err != nil {
				return
			}
			var request map[string]any
			if err = json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			f.mu.Lock()
			f.calls = append(f.calls, request)
			f.mu.Unlock()
			response := map[string]any{"id": request["id"], "result": map[string]any{}}
			switch request["method"] {
			case "Target.getTargets":
				response["result"] = map[string]any{"targetInfos": []any{map[string]any{"targetId": "worker", "type": "worker"}, map[string]any{"targetId": "page-one", "type": "page"}}}
			case "Target.attachToTarget":
				response["result"] = map[string]any{"sessionId": "attached"}
			case "Runtime.evaluate":
				response["result"] = map[string]any{"result": map[string]any{"value": f.focus}}
			}
			if f.fail {
				response["error"] = map[string]any{"code": -32000}
			}
			data, _ := json.Marshal(response)
			if err := connection.Write(r.Context(), websocket.MessageText, data); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http")
}
func TestCDPNavigateUnicodeAndScopedFile(t *testing.T) {
	fixture := &cdpFixture{focus: true}
	root := t.TempDir()
	if err := os.WriteFile(root+"/report.html", []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := &fileServers{resolve: func(context.Context, string, string, string) (*os.Root, error) { return os.OpenRoot(root) }, servers: map[string]*http.Server{}, urls: map[string]string{}}
	defer files.close()
	sink := &downloadSink{}
	control := &cdpControl{endpoint: fixture.endpoint(t), files: files, sink: sink}
	commands := []runnerv1.BrowserPreviewCommand{
		{Action: "navigate", URL: "http://127.0.0.1:5173/"}, {Action: "text", Text: "中文🙂\n文本"},
		{Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "report.html"},
	}
	for _, command := range commands {
		if err := control.apply(t.Context(), command); err != nil {
			t.Fatal(err)
		}
	}
	if err := control.downloads(t.Context(), "", ""); err != nil {
		t.Fatal(err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	inserted, localFile := false, false
	for _, call := range fixture.calls {
		params := call["params"].(map[string]any)
		switch call["method"] {
		case "Input.insertText":
			inserted = params["text"] == "中文🙂\n文本"
		case "Page.navigate":
			localFile = localFile || strings.HasSuffix(params["url"].(string), "/report.html")
		}
	}
	if !inserted || !localFile {
		t.Fatal(inserted, localFile)
	}
}
func TestCDPFailures(t *testing.T) {
	fixture := &cdpFixture{}
	control := &cdpControl{endpoint: fixture.endpoint(t)}
	if err := control.apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "text", Text: "中文"}); err == nil {
		t.Fatal("unfocused input succeeded")
	}
	failed := &cdpFixture{fail: true}
	control.endpoint = failed.endpoint(t)
	if err := control.apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "navigate", URL: "https://example.com"}); err == nil {
		t.Fatal("protocol error lost")
	}
	control.endpoint = "ws://remote.example:9222"
	if err := control.apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "text", Text: "x"}); err == nil {
		t.Fatal("remote cdp accepted")
	}
}
