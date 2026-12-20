package localconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/localconnectortest"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestValidateDirectoryPathEnforcesSecurityRedLines(t *testing.T) {
	blocked := []string{
		"", " ", "/", "~", "~/", "C:\\", "C:", "/etc", "/etc/nginx",
		"/System/Library", "/usr/local", "/var/log", "C:\\Windows\\System32",
		"~/.ssh", "~/.ssh/keys", "~/.aws", "~/.kube", "~/.gnupg", "~/.config/gcloud",
		"/Users/alice", "/home/alice", "/Users/alice/Library/Keychains/login.keychain-db",
		"relative/path",
	}
	for _, raw := range blocked {
		if _, err := localconnector.ValidateDirectoryPath(raw); !errors.Is(err, localconnector.ErrForbiddenDirectory) {
			t.Fatalf("ValidateDirectoryPath(%q) = %v, want ErrForbiddenDirectory", raw, err)
		}
	}

	allowed := []string{"~/Github/fusion-harness", "/Users/alice/projects/app", "/home/alice/work/repo", "D:\\repos\\fusion"}
	for _, raw := range allowed {
		if got, err := localconnector.ValidateDirectoryPath(raw); err != nil || got != raw {
			t.Fatalf("ValidateDirectoryPath(%q) = (%q, %v), want allowed", raw, got, err)
		}
	}
}

func TestPairingExchangeAndWorkstationMutualExclusion(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	tier := localconnector.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return tier, nil })
	localconnector.SetServiceNow(svc, func() time.Time { return now })

	status, err := svc.Status(t.Context(), "user-1")
	if err != nil || status.State != localconnector.StateUnpaired || status.Paired {
		t.Fatalf("initial Status = %+v, %v", status, err)
	}

	pairing, err := svc.CreatePairing(t.Context(), "user-1")
	if err != nil || !strings.HasPrefix(pairing.Code, "lc-") {
		t.Fatalf("CreatePairing = %+v, %v", pairing, err)
	}

	now = now.Add(localconnector.PairingTTL + time.Second)
	if _, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{DeviceID: "dev-1"}); !errors.Is(err, localconnector.ErrPairingInvalid) {
		t.Fatalf("expired ExchangeDevice = %v, want ErrPairingInvalid", err)
	}

	now = now.Add(-localconnector.PairingTTL)
	pairing, err = svc.CreatePairing(t.Context(), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{
		DeviceID: "dev-mac", DeviceName: "MacBook Pro", OS: "darwin", Arch: "arm64", Version: "0.1.0",
	})
	if err != nil || exchanged.Token == "" || exchanged.TunnelPath != "/connector/v1/tunnel" {
		t.Fatalf("ExchangeDevice = %+v, %v", exchanged, err)
	}
	if _, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{DeviceID: "replay"}); !errors.Is(err, localconnector.ErrPairingInvalid) {
		t.Fatalf("replayed ExchangeDevice = %v, want ErrPairingInvalid", err)
	}

	status, err = svc.Status(t.Context(), "user-1")
	if err != nil || status.State != localconnector.StateOffline || !status.Paired || status.Online || status.DeviceName != "MacBook Pro" {
		t.Fatalf("offline Status = %+v, %v", status, err)
	}

	updated, err := svc.SaveWorkspaces(t.Context(), "user-1", status.Revision, []localconnector.DispatchedDirectory{
		{Path: "~/Github/fusion-harness", Label: "fusion-harness", Branch: "main"},
		{Path: "~/Github/fusion-harness/", Label: "dup"},
	})
	if err != nil || len(updated.DispatchedDirectories) != 1 || updated.Revision != status.Revision+1 {
		t.Fatalf("SaveWorkspaces = %+v, %v", updated, err)
	}
	if _, err := svc.SaveWorkspaces(t.Context(), "user-1", status.Revision, nil); !errors.Is(err, localconnector.ErrRevisionConflict) {
		t.Fatalf("stale SaveWorkspaces = %v, want ErrRevisionConflict", err)
	}

	tier = localconnector.TierWorkstation
	if err := svc.DisableForWorkstation(t.Context(), "user-1", "upgraded_to_workstation"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreatePairing(t.Context(), "user-1"); !errors.Is(err, localconnector.ErrWorkstationMutuallyExcl) {
		t.Fatalf("CreatePairing on workstation = %v, want ErrWorkstationMutuallyExcl", err)
	}
	wsStatus, err := svc.Status(t.Context(), "user-1")
	if err != nil || wsStatus.State != localconnector.StateDisabledWorkstation || wsStatus.Online {
		t.Fatalf("workstation Status = %+v, %v", wsStatus, err)
	}
}

func TestTunnelRPCAndHeartbeatAndDisableDisconnect(t *testing.T) {
	now := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	tier := localconnector.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return tier, nil })
	localconnector.SetServiceNow(svc, func() time.Time { return now })

	pairing, err := svc.CreatePairing(t.Context(), "user-ws")
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{DeviceID: "dev-ws", DeviceName: "Linux Box", OS: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.Hub().ServeTunnel(w, r, svc)
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"
	conn, wsResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + exchanged.Token}},
	})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket.Dial = %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	var initial localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &initial); err != nil || initial.Type != "workspaces_sync" {
		t.Fatalf("initial frame = %+v, %v", initial, err)
	}

	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "heartbeat"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)

	status, err := svc.Status(t.Context(), "user-ws")
	if err != nil || status.State != localconnector.StateOnline || !status.Online {
		t.Fatalf("online Status = %+v, %v", status, err)
	}

	headlessNext := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var req localconnector.Frame
			if readErr := wsjson.Read(context.Background(), conn, &req); readErr != nil {
				return
			}
			if req.Type != "rpc_request" {
				continue
			}
			switch req.Method {
			case "fs.pickNativeDirectory":
				if headlessNext {
					_ = wsjson.Write(context.Background(), conn, localconnector.Frame{
						Type:  "rpc_response",
						ID:    req.ID,
						Error: &localconnector.RPCError{Code: "headless_environment", Message: "no display"},
					})
					continue
				}
				res, _ := json.Marshal(localconnector.PickedDirectory{Path: "/Users/alice/projects/demo", Label: "demo", Branch: "feat/x"})
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{Type: "rpc_response", ID: req.ID, Result: res})
			case "fs.listDirs":
				res, _ := json.Marshal(localconnector.BrowseDirectoriesResult{
					ParentPath:  "/Users/alice",
					CurrentPath: "/Users/alice/projects",
					Entries:     []localconnector.BrowseDirectoryEntry{{Name: "demo", Path: "/Users/alice/projects/demo", Branch: "main"}},
				})
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{Type: "rpc_response", ID: req.ID, Result: res})
			}
		}
	}()

	picked, err := svc.PickDirectory(t.Context(), "user-ws", "选择工程目录")
	if err != nil || picked.Path != "/Users/alice/projects/demo" || picked.HeadlessFallbackRequired {
		t.Fatalf("PickDirectory = %+v, %v", picked, err)
	}

	headlessNext = true
	pickedHeadless, err := svc.PickDirectory(t.Context(), "user-ws", "选择工程目录")
	if err != nil || !pickedHeadless.HeadlessFallbackRequired {
		t.Fatalf("headless PickDirectory = %+v, %v", pickedHeadless, err)
	}

	browsed, err := svc.BrowseDirectories(t.Context(), "user-ws", "/Users/alice/projects")
	if err != nil || len(browsed.Entries) != 1 || browsed.Entries[0].Name != "demo" {
		t.Fatalf("BrowseDirectories = %+v, %v", browsed, err)
	}

	if err := svc.DisableForWorkstation(t.Context(), "user-ws", "upgraded_to_workstation"); err != nil {
		t.Fatal(err)
	}
	<-done
}

func TestDeviceRPCSaveWorkspacesAndUnpair(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return localconnector.TierCompanion, nil })
	localconnector.SetServiceNow(svc, func() time.Time { return now })

	pairing, err := svc.CreatePairing(t.Context(), "user-devrpc")
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{DeviceID: "dev-1", DeviceName: "Mac", OS: "darwin", Arch: "arm64"})
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"
	conn, wsResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + exchanged.Token}},
	})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket.Dial = %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	var initial localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &initial); err != nil || initial.Type != "workspaces_sync" {
		t.Fatalf("initial frame = %+v, %v", initial, err)
	}

	readUntilResponse := func(id string) localconnector.Frame {
		for {
			var f localconnector.Frame
			if err := wsjson.Read(t.Context(), conn, &f); err != nil {
				t.Fatalf("wsjson.Read = %v", err)
			}
			if f.Type == "device_rpc_response" && f.ID == id {
				return f
			}
		}
	}

	// 1. Malformed params and zero revision return invalid_request.
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-malformed", Method: "workspaces.save", Params: json.RawMessage(`"not-an-object"`)}); err != nil {
		t.Fatal(err)
	}
	malformedResp := readUntilResponse("d-malformed")
	if malformedResp.Error == nil || malformedResp.Error.Code != "invalid_request" {
		t.Fatalf("malformedResp = %+v, want invalid_request", malformedResp)
	}
	zeroRevParams, _ := json.Marshal(map[string]any{"expectedRevision": 0, "directories": []localconnector.DispatchedDirectory{}})
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-zerorev", Method: "workspaces.save", Params: zeroRevParams}); err != nil {
		t.Fatal(err)
	}
	zeroRevResp := readUntilResponse("d-zerorev")
	if zeroRevResp.Error == nil || zeroRevResp.Error.Code != "invalid_request" {
		t.Fatalf("zeroRevResp = %+v, want invalid_request", zeroRevResp)
	}

	// 2. Forbidden directory rejected cleanly.
	badParams, _ := json.Marshal(map[string]any{
		"expectedRevision": initial.Revision,
		"directories":      []localconnector.DispatchedDirectory{{Path: "~/.ssh", Label: "ssh"}},
	})
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-bad", Method: "workspaces.save", Params: badParams}); err != nil {
		t.Fatal(err)
	}
	badResp := readUntilResponse("d-bad")
	if badResp.Error == nil || badResp.Error.Code != "forbidden_directory" {
		t.Fatalf("badResp = %+v, want forbidden_directory", badResp)
	}

	// 2. Valid save updates revision and directories.
	goodParams, _ := json.Marshal(map[string]any{
		"expectedRevision": initial.Revision,
		"directories":      []localconnector.DispatchedDirectory{{Path: "/Users/alice/projects/app", Label: "app", Branch: "main"}},
	})
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-ok", Method: "workspaces.save", Params: goodParams}); err != nil {
		t.Fatal(err)
	}
	okResp := readUntilResponse("d-ok")
	if okResp.Error != nil {
		t.Fatalf("okResp error = %+v", okResp.Error)
	}
	var saveOut struct {
		Revision    uint64                               `json:"revision"`
		Directories []localconnector.DispatchedDirectory `json:"directories"`
	}
	if err := json.Unmarshal(okResp.Result, &saveOut); err != nil {
		t.Fatal(err)
	}
	if saveOut.Revision != initial.Revision+1 || len(saveOut.Directories) != 1 || saveOut.Directories[0].Branch != "main" {
		t.Fatalf("saveOut = %+v", saveOut)
	}

	// 3. Stale revision returns revision_conflict.
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-stale", Method: "workspaces.save", Params: goodParams}); err != nil {
		t.Fatal(err)
	}
	staleResp := readUntilResponse("d-stale")
	if staleResp.Error == nil || staleResp.Error.Code != "revision_conflict" {
		t.Fatalf("staleResp = %+v, want revision_conflict", staleResp)
	}

	// 4. Unsupported method returns unsupported_method.
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-unk", Method: "unknown.op"}); err != nil {
		t.Fatal(err)
	}
	unkResp := readUntilResponse("d-unk")
	if unkResp.Error == nil || unkResp.Error.Code != "unsupported_method" {
		t.Fatalf("unkResp = %+v, want unsupported_method", unkResp)
	}

	// 5. device.unpair replies { "unpaired": true } before closing tunnel with StatusPolicyViolation.
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{Type: "device_rpc_request", ID: "d-unpair", Method: "device.unpair", Params: json.RawMessage("{}")}); err != nil {
		t.Fatal(err)
	}
	unpairResp := readUntilResponse("d-unpair")
	if unpairResp.Error != nil || !strings.Contains(string(unpairResp.Result), `"unpaired":true`) {
		t.Fatalf("unpairResp = %+v", unpairResp)
	}
	var extra localconnector.Frame
	closeErr := wsjson.Read(t.Context(), conn, &extra)
	if websocket.CloseStatus(closeErr) != websocket.StatusPolicyViolation {
		t.Fatalf("expected StatusPolicyViolation close after device.unpair, got %v", closeErr)
	}
	st, err := svc.Status(t.Context(), "user-devrpc")
	if err != nil || st.State != localconnector.StateUnpaired || st.Paired {
		t.Fatalf("Status after unpair = (%+v, %v), want unpaired", st, err)
	}
}

func TestImportStagingLifecycleTTLOverwriteAndClear(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	tier := localconnector.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return tier, nil })
	localconnector.SetServiceNow(svc, func() time.Time { return now })

	pairing, err := svc.CreatePairing(t.Context(), "user-stg")
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{
		DeviceID: "dev-stg", DeviceName: "MacStudio", OS: "darwin", Arch: "arm64",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Empty initially.
	initial, err := svc.GetImportStaging(t.Context(), "user-stg")
	if err != nil || initial.Available || initial.ItemCount != nil {
		t.Fatalf("initial staging = (%+v, %v)", initial, err)
	}

	// Rejects missing/invalid token.
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer wrong", "", json.RawMessage(`{"schemaVersion":1,"items":[]}`)); !errors.Is(err, localconnector.ErrUnauthorized) {
		t.Fatalf("invalid token = %v, want ErrUnauthorized", err)
	}
	// Rejects invalid manifest.
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged.Token, "", json.RawMessage(`{"schemaVersion":2,"items":[]}`)); !errors.Is(err, localconnector.ErrInvalid) {
		t.Fatalf("invalid manifest = %v, want ErrInvalid", err)
	}

	// Stage first manifest (fallback deviceName from binding).
	m1 := json.RawMessage(`{"schemaVersion":1,"items":[{"id":"` + strings.Repeat("a", 64) + `","kind":"instructions","source":"codex","name":"AGENTS.md","text":"hello"}]}`)
	rec1, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged.Token, "", m1)
	if err != nil || rec1.DeviceName != "MacStudio" || rec1.ItemCount != 1 || !strings.HasPrefix(rec1.StagingID, "stg-") {
		t.Fatalf("stage 1 = (%+v, %v)", rec1, err)
	}
	if rec1.ExpiresAt.Sub(rec1.CreatedAt) != 30*time.Minute {
		t.Fatalf("ttl = %v, want 30m", rec1.ExpiresAt.Sub(rec1.CreatedAt))
	}

	// Stage second manifest overwrites first (latest 1 per user).
	now = now.Add(5 * time.Minute)
	m2 := json.RawMessage(`{"schemaVersion":1,"items":[{"id":"` + strings.Repeat("b", 64) + `","kind":"instructions","source":"codex","name":"AGENTS.md","text":"v2"},{"id":"` + strings.Repeat("c", 64) + `","kind":"instructions","source":"claude","name":"CLAUDE.md","text":"v2b"}]}`)
	rec2, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged.Token, "CustomName", m2)
	if err != nil || rec2.StagingID == rec1.StagingID || rec2.DeviceName != "CustomName" || rec2.ItemCount != 2 {
		t.Fatalf("stage 2 = (%+v, %v)", rec2, err)
	}

	got, err := svc.GetImportStaging(t.Context(), "user-stg")
	if err != nil || !got.Available || got.StagingID != rec2.StagingID || got.ItemCount == nil || *got.ItemCount != 2 || string(got.Manifest) != string(m2) {
		t.Fatalf("GetImportStaging = (%+v, %v)", got, err)
	}

	// Expires after 30 minutes.
	now = rec2.ExpiresAt
	expired, err := svc.GetImportStaging(t.Context(), "user-stg")
	if err != nil || expired.Available {
		t.Fatalf("expired GetImportStaging = (%+v, %v)", expired, err)
	}

	// Re-stage and verify ClearImportStaging, Unpair, and DisableForWorkstation all clear it.
	now = now.Add(-10 * time.Minute)
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged.Token, "", m1); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearImportStaging(t.Context(), "user-stg"); err != nil {
		t.Fatal(err)
	}
	if afterClear, err := svc.GetImportStaging(t.Context(), "user-stg"); err != nil || afterClear.Available {
		t.Fatalf("afterClear = (%+v, %v)", afterClear, err)
	}

	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged.Token, "", m1); err != nil {
		t.Fatal(err)
	}
	if err := svc.Unpair(t.Context(), "user-stg"); err != nil {
		t.Fatal(err)
	}
	if afterUnpair, err := svc.GetImportStaging(t.Context(), "user-stg"); err != nil || afterUnpair.Available {
		t.Fatalf("afterUnpair = (%+v, %v)", afterUnpair, err)
	}

	// Re-pair then upgrade to workstation -> Stage rejected with 409 & staging cleared.
	pairing2, _ := svc.CreatePairing(t.Context(), "user-stg")
	exchanged2, _ := svc.ExchangeDevice(t.Context(), pairing2.Code, localconnector.DeviceMeta{DeviceID: "dev-2", DeviceName: "Mac2"})
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged2.Token, "", m1); err != nil {
		t.Fatal(err)
	}
	tier = localconnector.TierWorkstation
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged2.Token, "", m1); !errors.Is(err, localconnector.ErrWorkstationMutuallyExcl) {
		t.Fatalf("workstation stage = %v, want ErrWorkstationMutuallyExcl", err)
	}
	if err := svc.DisableForWorkstation(t.Context(), "user-stg", ""); err != nil {
		t.Fatal(err)
	}
	if afterWS, err := svc.GetImportStaging(t.Context(), "user-stg"); err != nil || afterWS.Available {
		t.Fatalf("afterWS = (%+v, %v)", afterWS, err)
	}
	if _, err := svc.StageDeviceImport(t.Context(), "Bearer "+exchanged2.Token, "", m1); !errors.Is(err, localconnector.ErrUnauthorized) {
		t.Fatalf("disabled workstation stage = %v, want ErrUnauthorized", err)
	}
}
