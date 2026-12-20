package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestSendDirectTextByUnionID(t *testing.T) {
	t.Parallel()
	var gotType, gotID, gotMsgType, gotUUID, gotContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t-token","expire":7200}`))
		case "/open-apis/im/v1/messages":
			gotType = r.URL.Query().Get("receive_id_type")
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			gotID = body["receive_id"]
			gotMsgType = body["msg_type"]
			gotUUID = body["uuid"]
			gotContent = body["content"]
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"message_id":"om_dm_1"}}`))
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	err := SendDirectTextByUnionID(context.Background(), srv.URL, "cli_app", "sec_app", "on_union_123", "请点击链接完成授权", "uuid-dm-1")
	if err != nil {
		t.Fatalf("SendDirectTextByUnionID err = %v", err)
	}
	if gotType != "union_id" || gotID != "on_union_123" || gotMsgType != "text" || gotUUID != "uuid-dm-1" || !strings.Contains(gotContent, "请点击链接完成授权") {
		t.Fatalf("unexpected request params: type=%q id=%q msgType=%q uuid=%q content=%q", gotType, gotID, gotMsgType, gotUUID, gotContent)
	}

	if err := SendDirectTextByUnionID(context.Background(), "", "cli_app", "sec_app", "on_union_123", "hello", "u1"); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("missing domain err = %v, want ErrInvalid", err)
	}
}

func TestSendDirectCardByOpenID(t *testing.T) {
	t.Parallel()
	var gotType, gotID, gotMsgType, gotUUID, gotContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t-token","expire":7200}`))
		case "/open-apis/im/v1/messages":
			gotType = r.URL.Query().Get("receive_id_type")
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			gotID = body["receive_id"]
			gotMsgType = body["msg_type"]
			gotUUID = body["uuid"]
			gotContent = body["content"]
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"message_id":"om_card_1"}}`))
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	card := `{"schema":"2.0","body":{"elements":[]}}`
	err := SendDirectCardByOpenID(context.Background(), srv.URL, "cli_app", "sec_app", "ou_open_123", card, "uuid-card-1")
	if err != nil {
		t.Fatalf("SendDirectCardByOpenID err = %v", err)
	}
	if gotType != "open_id" || gotID != "ou_open_123" || gotMsgType != "interactive" || gotUUID != "uuid-card-1" || gotContent != card {
		t.Fatalf("unexpected request params: type=%q id=%q msgType=%q uuid=%q content=%q", gotType, gotID, gotMsgType, gotUUID, gotContent)
	}
	if err := SendDirectCardByOpenID(context.Background(), srv.URL, "cli_app", "sec_app", "", card, "uuid-card-1"); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("missing open_id err = %v, want ErrInvalid", err)
	}
}
