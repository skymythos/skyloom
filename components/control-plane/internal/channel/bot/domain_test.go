package botchannel

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// TestReplyGatewayReplyFreezesRoute 验证授权边界保留显式路由，并在路由缺失时
// 依次从收到的话题和触发消息推导回复目标。
func TestReplyGatewayReplyFreezesRoute(t *testing.T) {
	delivery := json.RawMessage(`{"provider":"checkpoint"}`)
	reply := Reply{
		ID:         "reply-1",
		Event:      Event{Provider: "lark", TenantID: "tenant-1", ChatID: "chat-1", MessageID: "message-1", ThreadID: "thread-1"},
		Threaded:   true,
		Text:       "answer",
		Streaming:  true,
		Revision:   4,
		LeaseToken: "lease-1",
		Delivery:   delivery,
	}

	gateway := reply.GatewayReply()
	if gateway.ID != reply.ID || gateway.Provider != "lark" || gateway.TenantID != "tenant-1" || gateway.ChatID != "chat-1" || gateway.ReplyTo != "thread-1" || !gateway.Threaded || gateway.Text != reply.Text || !gateway.Streaming || gateway.Revision != 4 || gateway.LeaseToken != "lease-1" {
		t.Fatalf("GatewayReply() = %#v", gateway)
	}
	if !bytes.Equal(gateway.Delivery, delivery) {
		t.Fatalf("GatewayReply() delivery = %s, want %s", gateway.Delivery, delivery)
	}

	reply.ReplyTo, reply.Event.ThreadID = "frozen-root", ""
	if gateway = reply.GatewayReply(); gateway.ReplyTo != "frozen-root" {
		t.Fatalf("GatewayReply() explicit route = %q, want frozen-root", gateway.ReplyTo)
	}
	reply.ReplyTo = ""
	if gateway = reply.GatewayReply(); gateway.ReplyTo != "message-1" {
		t.Fatalf("GatewayReply() message fallback = %q, want message-1", gateway.ReplyTo)
	}
}

// TestSessionTaskDraftPersistsAsJSON 验证草稿随会话 body 持久化；旧版本遗留的
// 字符串 draft 字段被忽略，克隆后修改不影响原快照。
func TestSessionTaskDraftPersistsAsJSON(t *testing.T) {
	var legacy Session
	if err := json.Unmarshal([]byte(`{"userId":"user-1","mode":"assistant","draft":"old"}`), &legacy); err != nil || legacy.TaskDraft != nil {
		t.Fatalf("decode legacy session = %#v, %v", legacy, err)
	}
	draft := &TaskDraft{ID: "draft-1", Revision: 3, WorkspaceID: "workspace-1", KnowledgeBaseIDs: []string{"kb-1"}, FlowInputs: map[string]string{"goal": "a"}, ModelRef: &imgateway.ModelRef{GatewayID: "gateway", Model: "model"}}
	raw, err := json.Marshal(Session{UserID: "user-1", TaskDraft: draft})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Session
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded.TaskDraft == nil || decoded.TaskDraft.Revision != 3 || decoded.TaskDraft.FlowInputs["goal"] != "a" || decoded.TaskDraft.ModelRef.Model != "model" {
		t.Fatalf("round trip = %s, %#v, %v", raw, decoded.TaskDraft, err)
	}
	clone := draft.Clone()
	clone.KnowledgeBaseIDs[0], clone.FlowInputs["goal"], clone.ModelRef.Model = "kb-2", "b", "other"
	if draft.KnowledgeBaseIDs[0] != "kb-1" || draft.FlowInputs["goal"] != "a" || draft.ModelRef.Model != "model" {
		t.Fatalf("Clone() shares state: %#v", draft)
	}
	if (*TaskDraft)(nil).Clone() != nil {
		t.Fatal("Clone(nil) != nil")
	}
}
