package lark

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestSDKExecutionAcknowledgementTargetsOriginalMessageAndCurrentScope(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"test-ack-token","expire":7200}`))
			return
		}
		if r.URL.Path != "/open-apis/im/v1/messages/original-message/reactions" {
			t.Errorf("unexpected target %s", r.URL.Path)
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[],"has_more":false}}`))
			return
		}
		var body struct {
			ReactionType struct {
				EmojiType string `json:"emoji_type"`
			} `json:"reaction_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ReactionType.EmojiType != "OK" {
			t.Error("bad reaction body")
		}
		calls++
		_, _ = w.Write([]byte(`{"code":0,"data":{"reaction_id":"reaction-1"}}`))
	}))
	defer server.Close()
	adapter := &SDKAdapter{config: SDKConfig{AppID: "ack-test-app", AppSecret: "test-secret", Provider: "lark", TenantID: "tenant", Domain: server.URL}}
	reply := imgateway.Reply{Provider: "lark", TenantID: "tenant", ReplyTo: "original-message"}
	if err := adapter.Acknowledge(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.TenantID = "other"
	if err := adapter.Acknowledge(t.Context(), reply); err == nil || calls != 1 {
		t.Fatal("cross-tenant acknowledgement accepted")
	}
}

func TestProcessingReactionBecomesOKWithoutRemovingOtherReactions(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"reaction-test","expire":7200}`))
			return
		}
		switch r.Method {
		case http.MethodPost:
			var body struct {
				ReactionType struct {
					EmojiType string `json:"emoji_type"`
				} `json:"reaction_type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, body.ReactionType.EmojiType)
			_, _ = w.Write([]byte(`{"code":0,"data":{"reaction_id":"created"}}`))
		case http.MethodGet:
			if r.URL.Query().Get("reaction_type") != "OnIt" {
				t.Fatal("unfiltered reaction lookup")
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"reaction_id":"ours","operator":{"operator_type":"app","operator_id":"reaction-app"}},{"reaction_id":"other-app","operator":{"operator_type":"app","operator_id":"another"}},{"reaction_id":"human","operator":{"operator_type":"user","operator_id":"reaction-app"}}],"has_more":false}}`))
		case http.MethodDelete:
			calls = append(calls, r.URL.Path)
			_, _ = w.Write([]byte(`{"code":0}`))
		}
	}))
	defer server.Close()
	adapter := &SDKAdapter{config: SDKConfig{AppID: "reaction-app", AppSecret: "test-secret", Provider: "lark", TenantID: "tenant", Domain: server.URL}}
	reply := imgateway.Reply{Provider: "lark", TenantID: "tenant", ReplyTo: "original-message", Streaming: true}
	if err := adapter.Acknowledge(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.Streaming = false
	if err := adapter.Acknowledge(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0] != "OnIt" || calls[1] != "OK" || calls[2] != "/open-apis/im/v1/messages/original-message/reactions/ours" {
		t.Fatal(calls)
	}
}
