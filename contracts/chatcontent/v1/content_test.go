package chatcontent

import (
	"encoding/json"
	"reflect"
	"testing"
)

// JSON 传输必须保留正文尚未加载和明确清空的差别，不能让旧 text 恢复已清空的正文。
func TestSnapshotJSONKeepsEmptyBodyAndUnloadedReferenceDistinct(t *testing.T) {
	for _, snapshot := range []Snapshot{
		{ID: "message", Role: "assistant", Text: "旧文字", Content: []Part{}, ContentRevision: 2},
		{ID: "message", Role: "assistant", ContentRevision: 3, ContentRef: &Reference{ID: "object", SHA256: "digest", Size: 123}},
	} {
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		var restored Snapshot
		if err = json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &restored); err != nil {
			t.Fatal(err)
		}
		_, present := fields["content"]
		if present != (snapshot.Content != nil) || !reflect.DeepEqual(snapshot, restored) {
			t.Fatalf("body presence changed during transport: %s", raw)
		}
	}
}

func TestSnapshotJSONPreservesOrderedPartsProtocolAndVersion(t *testing.T) {
	snapshot := Snapshot{ID: "message", Role: "assistant", ContentRevision: 5, Content: []Part{
		{Type: TextPart, ID: "first", Text: "说明"},
		{Type: UIPart, ID: "card", Format: "future.ui/1", Candidate: json.RawMessage(`{"value":"展示数据"}`), ToolCallID: "call", Revision: 4},
		{Type: TextPart, ID: "last", Text: "结论"},
	}}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var restored Snapshot
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot, restored) {
		t.Fatalf("ordered body changed: %s", raw)
	}
	snapshot.Content[1].Candidate = json.RawMessage(`{`)
	if _, err = json.Marshal(snapshot); err == nil {
		t.Fatal("invalid raw candidate silently serialized")
	}
}
