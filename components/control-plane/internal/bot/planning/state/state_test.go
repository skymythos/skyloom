package planningstate

import "testing"

// PostgreSQL JSONB 会改变空白和字段顺序；恢复时摘要必须仍绑定同一内容，并保留大整数精度。
func TestDigestStableAcrossJSONBFormatting(t *testing.T) {
	original := []byte(`{"b":9007199254740993,"a":{"y":2,"x":1}}`)
	persisted := []byte(`{ "a": {"x": 1, "y": 2}, "b": 9007199254740993 }`)
	if Digest(original) != Digest(persisted) {
		t.Fatal("JSONB formatting changed digest")
	}
	if Digest(original) == Digest([]byte(`{"b":9007199254740992,"a":{"y":2,"x":1}}`)) {
		t.Fatal("integer precision lost")
	}
}
