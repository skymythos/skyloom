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

func TestInitialReplyPositionAndFrozenThread(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "thread"}[threaded], func(t *testing.T) {
			a, store, _, _ := fixture(t)
			role := a.cfg.RoleIngress
			r := imgateway.Reply{ID: "r", Provider: "slack", TenantID: "T1", ChatID: "C1", ReplyTo: "root", Threaded: threaded, ChatType: imgateway.ChatTypeGroup, Text: "hello", Revision: 1, ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
			a.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if _, ok := body["thread_ts"]; ok != threaded || threaded && body["thread_ts"] != "root" {
					t.Fatalf("body=%+v", body)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"C1","ts":"12.4"}`)), Header: http.Header{}}, nil
			})
			if err := a.SendBotReply(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			store.mu.Lock()
			r.Delivery = append([]byte(nil), store.raw...)
			store.mu.Unlock()
			r.Revision++
			r.Threaded = !r.Threaded
			if err := a.SendBotReply(t.Context(), r); !errors.Is(err, imgateway.ErrInvalid) {
				t.Fatalf("changed route=%v", err)
			}
		})
	}
}
