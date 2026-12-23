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

type stubRemoteBridge struct {
	hub *localconnector.Hub
}

func (s *stubRemoteBridge) HandleRemoteRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == "remote.chat.send" {
		raw, err := s.hub.CallDevice(ctx, userID, "fs.list", json.RawMessage(`{"path":"~"}`))
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Method string          `json:"method"`
			Device json.RawMessage `json:"device"`
			Params json.RawMessage `json:"params"`
		}{Method: method, Device: raw, Params: params})
	}
	return json.Marshal(struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{Method: method, Params: params})
}

func (s *stubRemoteBridge) SubscribeRemoteEvents(ctx context.Context, userID string, params json.RawMessage) ([]localconnector.RemoteWorkspaceEvent, <-chan localconnector.RemoteWorkspaceEvent, func(), error) {
	ch := make(chan localconnector.RemoteWorkspaceEvent, 2)
	ch <- localconnector.RemoteWorkspaceEvent{
		ConversationID: "conv-1",
		WorkspaceID:    "ws-1",
		Cursor:         2,
		Type:           "turn.running",
		Data:           json.RawMessage(`{"delta":"hi"}`),
	}
	return []localconnector.RemoteWorkspaceEvent{{
		ConversationID: "conv-1",
		WorkspaceID:    "ws-1",
		Cursor:         1,
		Type:           "turn.accepted",
	}}, ch, func() {}, nil
}

func TestRemoteTunnelMultiplexingConcurrentCallAndEvents(t *testing.T) {
	tier := localconnector.TierCompanion
	hub := localconnector.NewHub()
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, hub, func(context.Context, string) (string, error) { return tier, nil })
	if err := svc.SetRemoteBridge(&stubRemoteBridge{hub: hub}); err != nil {
		t.Fatal(err)
	}

	pairing, err := svc.CreatePairing(t.Context(), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{
		DeviceID: "solir-1", DeviceName: "MacBook", OS: "darwin", Arch: "arm64", Version: "1.0.0",
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + exchanged.Token},
		},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	var syncFrame localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &syncFrame); err != nil {
		t.Fatal(err)
	}
	if syncFrame.Type != "workspaces_sync" {
		t.Fatalf("first frame = %q, want workspaces_sync", syncFrame.Type)
	}

	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{
		Type:   "device_rpc_request",
		ID:     "req-send",
		Method: "remote.chat.send",
		Params: json.RawMessage(`{"text":"hello"}`),
	}); err != nil {
		t.Fatal(err)
	}

	var toolFrame localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &toolFrame); err != nil {
		t.Fatal(err)
	}
	if toolFrame.Type != "rpc_request" || toolFrame.Method != "fs.list" {
		t.Fatalf("unexpected intermediate frame = %+v", toolFrame)
	}
	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{
		Type:   "rpc_response",
		ID:     toolFrame.ID,
		Result: json.RawMessage(`{"entries":["a"]}`),
	}); err != nil {
		t.Fatal(err)
	}

	var sendResp localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &sendResp); err != nil {
		t.Fatal(err)
	}
	if sendResp.Type != "device_rpc_response" || sendResp.ID != "req-send" || sendResp.Error != nil {
		t.Fatalf("sendResp = %+v", sendResp)
	}

	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{
		Type:   "device_rpc_request",
		ID:     "req-sub",
		Method: "remote.events.subscribe",
		Params: json.RawMessage(`{"conversationId":"conv-1","afterCursor":0}`),
	}); err != nil {
		t.Fatal(err)
	}

	var subResp, evFrame localconnector.Frame
	gotSub := false
	gotEv := false
	for !gotSub || !gotEv {
		var f localconnector.Frame
		if err := wsjson.Read(t.Context(), conn, &f); err != nil {
			t.Fatal(err)
		}
		if f.Type == "device_rpc_response" && f.ID == "req-sub" {
			subResp = f
			gotSub = true
		} else if f.Type == "remote_event" {
			evFrame = f
			gotEv = true
		}
	}
	if subResp.Error != nil || evFrame.SubscriptionID == "" {
		t.Fatalf("subResp=%+v evFrame=%+v", subResp, evFrame)
	}

	if err := wsjson.Write(t.Context(), conn, localconnector.Frame{
		Type:   "device_rpc_request",
		ID:     "req-unsub",
		Method: "remote.events.unsubscribe",
		Params: json.RawMessage(`{"subscriptionId":"` + evFrame.SubscriptionID + `"}`),
	}); err != nil {
		t.Fatal(err)
	}
	var unsubResp localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &unsubResp); err != nil {
		t.Fatal(err)
	}
	if unsubResp.Error != nil || unsubResp.ID != "req-unsub" {
		t.Fatalf("unsubResp = %+v", unsubResp)
	}

	tier = localconnector.TierWorkstation
	if _, err := svc.HandleRemoteRPC(t.Context(), "user-1", "remote.chat.list", nil); !errors.Is(err, localconnector.ErrWorkstationMutuallyExcl) {
		t.Fatalf("workstation HandleRemoteRPC = %v, want ErrWorkstationMutuallyExcl", err)
	}
}
