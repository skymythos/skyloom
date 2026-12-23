package agentconversationv1

import "testing"

// 重试和跨进程计算必须命中同一Run，workspace和turn边界不能因字符串拼接产生碰撞。
func TestObservabilityRunIdentityIsStableAndScoped(t *testing.T) {
	first := ObservabilityRunID("workspace", "turn")
	if first != ObservabilityRunID("workspace", "turn") || len(first) != 36 {
		t.Fatalf("unstable run identity: %q", first)
	}
	for _, pair := range [][2]string{{"other", "turn"}, {"workspace", "other"}, {"ab", "c"}, {"a", "bc"}} {
		if first == ObservabilityRunID(pair[0], pair[1]) {
			t.Fatalf("identity collision for %v", pair)
		}
	}
	if ObservabilityRunID("ab", "c") == ObservabilityRunID("a", "bc") {
		t.Fatal("workspace boundary lost")
	}
}
