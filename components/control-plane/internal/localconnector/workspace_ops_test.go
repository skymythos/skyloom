package localconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/localconnectortest"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestWorkspaceOpsAuthorizeAndForwardOverTunnel(t *testing.T) {
	tier := localconnector.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return tier, nil })

	pairing, err := svc.CreatePairing(t.Context(), "u-ops")
	if err != nil {
		t.Fatal(err)
	}
	exch, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{DeviceID: "dev-ops", DeviceName: "Mac", OS: "darwin", Arch: "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	st, err := svc.Status(t.Context(), "u-ops")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveWorkspaces(t.Context(), "u-ops", st.Revision, []localconnector.DispatchedDirectory{{ID: "ws-loop", Path: "~/Github/LoopForge", Label: "LoopForge"}}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(svc.ServeTunnel))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/connector/v1/tunnel"
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + exch.Token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var f localconnector.Frame
			if wsjson.Read(t.Context(), conn, &f) != nil {
				return
			}
			if f.Type != "rpc_request" {
				continue
			}
			var res any
			switch f.Method {
			case "capabilities.get":
				res = map[string]any{"browserMode": "attach", "desktopVSCodeAvailable": true, "vscodeWebAvailable": true, "vscodeWebSource": "bundled_code_server"}
			case "fs.tree":
				res = map[string]any{"files": []map[string]any{{"path": "README.md", "name": "README.md", "kind": "file", "size": 12}}, "truncated": false}
			case "ide.openVSCodeWeb":
				var in struct {
					Target string `json:"target"`
				}
				_ = json.Unmarshal(f.Params, &in)
				if in.Target == "desktop" {
					res = map[string]any{"supported": true, "source": "desktop_vscode", "openedTarget": "desktop"}
				} else {
					res = map[string]any{"supported": true, "source": "bundled_code_server", "openedTarget": "web", "url": "http://127.0.0.1:41234/?tkn=abc&folder=x"}
				}
			case "browser.configure":
				res = map[string]any{"mode": "attach"}
			default:
				res = map[string]any{"ok": true, "opened": true}
			}
			raw, _ := json.Marshal(res)
			_ = wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: raw})
		}
	}()

	// Wait for tunnel registration.
	var online bool
	for range 40 {
		s, err := svc.Status(t.Context(), "u-ops")
		if err != nil || !s.Online {
			continue
		}
		online = true
		if s.BrowserMode != "attach" || !s.DesktopVSCodeAvailable || !s.VSCodeWebAvailable || s.VSCodeWebSource != "bundled_code_server" {
			t.Fatalf("unexpected capabilities merged into Status: %+v", s)
		}
		break
	}
	if !online {
		t.Fatal("tunnel never came online")
	}

	if _, err := svc.ListWorkspaceFiles(t.Context(), "u-ops", "unknown-dir"); !errors.Is(err, localconnector.ErrForbiddenDirectory) {
		t.Fatalf("expected ErrForbiddenDirectory for unknown dir, got %v", err)
	}
	files, err := svc.ListWorkspaceFiles(t.Context(), "u-ops", "")
	if err != nil || files.DirectoryID != "ws-loop" || len(files.Files) != 1 {
		t.Fatalf("ListWorkspaceFiles = (%+v, %v)", files, err)
	}
	if _, err := svc.OpenWorkspaceIDE(t.Context(), "u-ops", "ws-loop", "invalid", false); !errors.Is(err, localconnector.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for invalid target, got %v", err)
	}
	desktopRes, err := svc.OpenWorkspaceIDE(t.Context(), "u-ops", "ws-loop", "desktop", false)
	if err != nil || !desktopRes.Supported || desktopRes.Source != "desktop_vscode" || desktopRes.OpenedTarget != "desktop" {
		t.Fatalf("OpenWorkspaceIDE(desktop) = (%+v, %v)", desktopRes, err)
	}
	ideRes, err := svc.OpenWorkspaceIDE(t.Context(), "u-ops", "ws-loop", "web", false)
	if err != nil || !ideRes.Supported || ideRes.Source != "bundled_code_server" || ideRes.OpenedTarget != "web" {
		t.Fatalf("OpenWorkspaceIDE(web) = (%+v, %v)", ideRes, err)
	}
	if _, err := svc.OpenBrowserURL(t.Context(), "u-ops", "file:///etc/passwd"); !errors.Is(err, localconnector.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for unsafe url, got %v", err)
	}
	if cfg, err := svc.ConfigureBrowser(t.Context(), "u-ops", "attach"); err != nil || cfg.Mode != "attach" {
		t.Fatalf("ConfigureBrowser = (%+v, %v)", cfg, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	<-done
}
