package agentruntime

import "slices"

// LookupChatRuntime 返回可用于会话的 Harness 定义。
func LookupChatRuntime(runtimeID string) (Descriptor, bool) {
	return Lookup(runtimeID)
}

func SupportsChatRuntime[P ~string](runtimeID string, protocol P) bool {
	descriptor, ok := LookupChatRuntime(runtimeID)
	return ok && slices.Contains(descriptor.ModelProtocols, string(protocol))
}
