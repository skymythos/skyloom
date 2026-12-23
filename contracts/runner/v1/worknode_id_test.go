package runnerv1

import (
	"bytes"
	"strings"
	"testing"

	runnerproto "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestWorkNodeIDJSONNamePreservesProtobufFieldNumber(t *testing.T) {
	event := &runnerproto.ExecutionEvent{WorkNodeId: "node"}
	wire, err := proto.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	// 节点 ID 仍占用字段 5，改名不改变已有 protobuf 二进制字段编号。
	if !bytes.Equal(wire, []byte{0x2a, 4, 'n', 'o', 'd', 'e'}) {
		t.Fatalf("节点 ID 的二进制编号发生变化: %x", wire)
	}
	content, err := protojson.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte(`"workNodeId"`)) || bytes.Contains(content, []byte(`"stageId"`)) {
		t.Fatalf("节点 ID 的 JSON 字段不正确: %s", content)
	}
	var decoded runnerproto.ExecutionEvent
	if err := protojson.Unmarshal(content, &decoded); err != nil || decoded.GetWorkNodeId() != "node" {
		t.Fatalf("节点 ID 往返失败: %v", err)
	}
	if err := protojson.Unmarshal([]byte(`{"stageId":"node"}`), &decoded); err == nil || !strings.Contains(err.Error(), "stageId") {
		t.Fatalf("旧 JSON 字段未明确拒绝: %v", err)
	}
}
