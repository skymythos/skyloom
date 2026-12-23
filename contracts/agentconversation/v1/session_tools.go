package agentconversationv1

const OperationSessionToolsCapabilities = "session.tools.capabilities"

// SessionToolsCapabilities 在已鉴权的 Runtime 连接上声明支持的本地工具协议。
// RuntimeGeneration 必须匹配同一连接的准入代次；旧 Runner 的 invalid 仅表示不支持。
type SessionToolsCapabilities struct {
	Versions          []int  `json:"versions"`
	RuntimeGeneration uint64 `json:"runtimeGeneration"`
}
