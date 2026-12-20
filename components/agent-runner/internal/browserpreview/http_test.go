package browserpreview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
)

func internalRequest(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	request := httptest.NewRequest(method, runnerv1.BrowserPreviewPrefix+path, bytes.NewReader(data))
	request.Header.Set("X-Forwarded-User", "u1")
	request.Header.Set("X-Fusion-Runtime-Generation", "2")
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, request)
	return result
}
func TestHTTPAuthorityAndCommands(t *testing.T) {
	service := newTestService(t, &fakeDriver{}, time.Minute)
	handler := Handler(service, "u1", 2)
	request := httptest.NewRequest("GET", runnerv1.BrowserPreviewPrefix+"/status", nil)
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, request)
	if result.Code != 403 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, Handler(nil, "u1", 2), "GET", "/status", nil); result.Code != 503 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, handler, "GET", "/status", nil); result.Code != 200 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, handler, "DELETE", "/status", nil); result.Code != 404 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, handler, "POST", "/control", map[string]any{"unknown": "x"}); result.Code != 400 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, handler, "POST", "/control", runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "start", ExpectedRevision: 1}); result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	status := awaitState(t, service, "running")
	if result := internalRequest(t, handler, "POST", "/control", runnerv1.BrowserPreviewCommand{Action: "heartbeat", OperationID: "bad", ExpectedRevision: status.Revision, SessionID: "other"}); result.Code != 409 {
		t.Fatal(result.Code)
	}
	if result := internalRequest(t, handler, "GET", "/view/other/vnc.html", nil); result.Code != 409 {
		t.Fatal(result.Code)
	}
	for _, name := range []string{"../private", "%2e%2e/private", "a\\b", "x/./a"} {
		if validViewPath(name) {
			t.Fatal(name)
		}
	}
}
func TestFixedViewProxyStripsAuthorityAndRevokesWebSocket(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Forwarded-User") != "" {
			t.Error("platform authority leaked")
		}
		if r.URL.Path == "/vnc.html" {
			w.Header().Set("Set-Cookie", "secret=bad")
			_, _ = w.Write([]byte("fixed view"))
			return
		}
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = connection.CloseNow() }()
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := connection.Write(ctx, websocket.MessageText, []byte("view-connected")); err != nil {
			return
		}
		_, _, _ = connection.Read(ctx)
	}))
	defer upstream.Close()
	service := newTestService(t, &fakeDriver{target: upstream.URL}, time.Minute)
	status := startTestSession(t, service)
	handler := Handler(service, "u1", 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-User", "u1")
		r.Header.Set("X-Fusion-Runtime-Generation", "2")
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	base := server.URL + runnerv1.BrowserPreviewPrefix + "/view/" + status.SessionID
	request, _ := http.NewRequest("GET", base+"/vnc.html", nil)
	request.Header.Set("Cookie", "session=platform")
	request.Header.Set("Authorization", "Bearer secret")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if string(body) != "fixed view" || response.Header.Get("Set-Cookie") != "" {
		t.Fatal(string(body), response.Header)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	connection, upgrade, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/websockify", nil)
	if upgrade != nil && upgrade.Body != nil {
		_ = upgrade.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.CloseNow() }()
	if _, data, err := connection.Read(ctx); err != nil || string(data) != "view-connected" {
		t.Fatal(string(data), err)
	}
	_, err = service.Apply(ctx, runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "stop", ExpectedRevision: status.Revision, SessionID: status.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := connection.Read(ctx); err == nil {
		t.Fatal("revoked websocket remained active")
	}
}

func TestViewProxyHandlesPackageJSONAndNoVNCScripts(t *testing.T) {
	rfbFixture := `
    _requestRemoteResize() {
        const size = this._screenSize();
        RFB.messages.setDesktopSize(this._sock, Math.floor(size.w), Math.floor(size.h), this._screenID, this._screenFlags);
    }
        const firstUpdate = !this._supportsSetDesktopSize;
        this._supportsSetDesktopSize = true;
        if (firstUpdate) {
            this._requestRemoteResize();
        }

        this._sock.rQskipBytes(1);  // number-of-screens
        for (let i = 0; i < numberOfScreens; i += 1) {
            if (i === 0) {
                this._screenID = this._sock.rQshiftBytes(4);
                this._screenFlags = this._sock.rQshiftBytes(4);
            } else {
                this._sock.rQskipBytes(16);
            }
        }
`
	uiFixture := `
        UI.rfb.scaleViewport = UI.getSetting('resize') === 'scale';
        UI.rfb.resizeSession = UI.getSetting('resize') === 'remote';
        UI.updateViewOnly(); // requires UI.rfb
    applyResizeMode() {
        UI.rfb.scaleViewport = UI.getSetting('resize') === 'scale';
    }
`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/package.json":
			t.Error("package.json should be handled locally without upstream 404")
		case "/app/error-handler.js":
			_, _ = w.Write([]byte("(function(){ function handleError(event, err) { return true; } })();"))
		case "/core/rfb.js":
			_, _ = w.Write([]byte(rfbFixture))
		case "/app/ui.js":
			_, _ = w.Write([]byte(uiFixture))
		case "/vnc.html":
			_, _ = w.Write([]byte("<html>vnc</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	service := newTestService(t, &fakeDriver{target: upstream.URL}, time.Minute)
	status := startTestSession(t, service)
	handler := Handler(service, "u1", 2)

	pkgResp := internalRequest(t, handler, "GET", "/view/"+status.SessionID+"/package.json", nil)
	if pkgResp.Code != 200 || !strings.Contains(pkgResp.Body.String(), `"version"`) {
		t.Fatalf("unexpected package.json response: %d %s", pkgResp.Code, pkgResp.Body.String())
	}

	errHandlerResp := internalRequest(t, handler, "GET", "/view/"+status.SessionID+"/app/error-handler.js", nil)
	if errHandlerResp.Code != 200 || !strings.Contains(errHandlerResp.Body.String(), "ResizeObserver loop") || !strings.Contains(errHandlerResp.Body.String(), "return true;") {
		t.Fatalf("unexpected error-handler.js response: %d %s", errHandlerResp.Code, errHandlerResp.Body.String())
	}

	rfbResp := internalRequest(t, handler, "GET", "/view/"+status.SessionID+"/core/rfb.js", nil)
	rfbBody := rfbResp.Body.String()
	firstUpdateIdx := strings.Index(rfbBody, "if (firstUpdate)")
	screenLoopIdx := strings.Index(rfbBody, "this._screenFlags = this._sock.rQshiftBytes(4);")
	if rfbResp.Code != 200 || firstUpdateIdx < 0 || screenLoopIdx < 0 || firstUpdateIdx < screenLoopIdx || !strings.Contains(rfbBody, "if (size.w < 100 || size.h < 100)") {
		t.Fatalf("unexpected core/rfb.js patch: code=%d firstUpdateIdx=%d screenLoopIdx=%d body=%s", rfbResp.Code, firstUpdateIdx, screenLoopIdx, rfbBody)
	}

	uiResp := internalRequest(t, handler, "GET", "/view/"+status.SessionID+"/app/ui.js", nil)
	uiBody := uiResp.Body.String()
	if uiResp.Code != 200 || strings.Count(uiBody, "UI.getSetting('resize') === 'remote'") < 2 || !strings.Contains(uiBody, "visibilitychange") || !strings.Contains(uiBody, "pointerdown") {
		t.Fatalf("unexpected app/ui.js patch: code=%d body=%s", uiResp.Code, uiBody)
	}

	vncResp := internalRequest(t, handler, "GET", "/view/"+status.SessionID+"/vnc.html", nil)
	if vncResp.Code != 200 || vncResp.Body.String() != "<html>vnc</html>" {
		t.Fatalf("unexpected vnc.html response: %d %s", vncResp.Code, vncResp.Body.String())
	}
}

func TestHTTPTextBudgetCountsDecodedTextInsteadOfEscapedJSON(t *testing.T) {
	driver := &fakeDriver{}
	service := newTestService(t, driver, time.Minute)
	status := startTestSession(t, service)
	handler := Handler(service, "u1", 2)
	for index, text := range []string{strings.Repeat("\"", 16<<10), strings.Repeat("\n", 16<<10), strings.Repeat("\x01", 16<<10)} {
		command := runnerv1.BrowserPreviewCommand{Action: "text", OperationID: fmt.Sprintf("escaped-%d", index), ExpectedRevision: status.Revision, SessionID: status.SessionID, Text: text}
		response := internalRequest(t, handler, http.MethodPost, "/control", command)
		if response.Code != http.StatusOK {
			t.Fatalf("legal 16KiB decoded text rejected: %d %s", response.Code, response.Body.String())
		}
		if got := (<-driver.calls).Text; got != text {
			t.Fatal("HTTP boundary changed text")
		}
	}
	over := runnerv1.BrowserPreviewCommand{Action: "text", OperationID: "too-large", ExpectedRevision: status.Revision, SessionID: status.SessionID, Text: strings.Repeat("a", (16<<10)+1)}
	if response := internalRequest(t, handler, http.MethodPost, "/control", over); response.Code != http.StatusBadRequest {
		t.Fatal(response.Code)
	}
}
