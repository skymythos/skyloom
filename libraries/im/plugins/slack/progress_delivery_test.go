package slack

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestFinalGroupReplyUpdatesConfirmedProgressMessage(t *testing.T) {
	a, store, _, _ := fixture(t)
	role := a.cfg.RoleIngress
	progress := imgateway.Reply{
		ID: "group-progress:run-1", Provider: "slack", TenantID: role.ExternalScope, ChatID: "C1",
		ChatType: imgateway.ChatTypeGroup, ReplyTo: "10.1", Threaded: true, Text: "working",
		Streaming: true, Revision: 4, ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID,
		ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration,
	}
	var paths []string
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["channel"] != "C1" || (len(paths) == 1 && body["thread_ts"] != "10.1") ||
			(len(paths) == 2 && (body["ts"] != "12.4" || body["thread_ts"] != nil || body["text"] != "complete")) {
			t.Fatalf("wrong route or final body: %+v", body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"C1","ts":"12.4"}`)), Header: http.Header{}}, nil
	})
	if err := a.SendBotReply(t.Context(), progress); err != nil {
		t.Fatal(err)
	}
	final := progress
	final.ID, final.Streaming, final.Revision, final.Text = "groupchat:group:topic:8", false, 1, "complete"
	final.Delivery = store.raw
	for _, change := range []func(*imgateway.Reply){
		func(r *imgateway.Reply) { r.ProgressReplyID = "" },
		func(r *imgateway.Reply) { r.ProgressReplyID = "group-progress:another-run" },
		func(r *imgateway.Reply) { r.ReplyTo = "other-thread" },
	} {
		rejected := final
		rejected.ProgressReplyID = progress.ID
		change(&rejected)
		if err := a.SendBotReply(t.Context(), rejected); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatalf("unexpected result for rejected handoff: %v", err)
		}
	}
	final.ProgressReplyID = progress.ID
	if err := a.SendBotReply(t.Context(), final); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/api/chat.postMessage,/api/chat.update" {
		t.Fatalf("methods=%v", paths)
	}
	var checkpoint delivery
	if err := json.Unmarshal(store.raw, &checkpoint); err != nil || checkpoint.Pending ||
		checkpoint.TS != "12.4" || checkpoint.ReplyID != final.ID || checkpoint.Revision != 1 {
		t.Fatalf("final checkpoint=%+v err=%v", checkpoint, err)
	}
}

func TestFinalReplySendsAfterUnconfirmedProgressWithoutReplayingIt(t *testing.T) {
	a, store, _, _ := fixture(t)
	role := a.cfg.RoleIngress
	progress := imgateway.Reply{
		ID: "group-progress:run-2", Provider: "slack", TenantID: role.ExternalScope, ChatID: "C2",
		ChatType: imgateway.ChatTypeGroup, Text: "working", Streaming: true, Revision: 1,
		ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope,
		ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration,
	}
	requests := 0
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return nil, errors.New("response lost")
		}
		if r.URL.Path != "/api/chat.postMessage" {
			t.Fatalf("uncertain progress must not be reused: %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["text"] != "complete" {
			t.Fatalf("body=%v err=%v", body, err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"C2","ts":"12.6"}`)), Header: http.Header{}}, nil
	})
	if err := a.SendBotReply(t.Context(), progress); !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatal(err)
	}
	progress.Delivery, progress.Revision = store.raw, 2
	if err := a.SendBotReply(t.Context(), progress); !errors.Is(err, imgateway.ErrUnavailable) || requests != 1 {
		t.Fatalf("progress replay triggered network: %v calls=%d", err, requests)
	}
	final := progress
	final.ID, final.ProgressReplyID, final.Streaming, final.Revision, final.Text = "groupchat:group:topic:9", progress.ID, false, 1, "complete"
	if err := a.SendBotReply(t.Context(), final); err != nil || requests != 2 {
		t.Fatalf("confirmed final delivery did not recover: %v calls=%d", err, requests)
	}
}
