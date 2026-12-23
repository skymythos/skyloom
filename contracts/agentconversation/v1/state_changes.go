package agentconversationv1

const OperationStateSnapshot = "state.snapshot"
const OperationStateWatch = "state.watch"
const OperationEventsWatch = "events.watch"

// StateChangeVersion 是 Workspace 内单一 topic 的持久水位，不是业务 CAS revision。
type StateChangeVersion struct {
	Topic   string `json:"topic"`
	Version uint64 `json:"version,string"`
}

// StateChangeSnapshot 是单一数据库读事务的完整向量；普通重启保留 SourceEpoch。
// RuntimeGeneration 由服务端填写；接收方须核验当前运行代次后才能使用快照。
// 新连接、SourceEpoch 或 RuntimeGeneration 改变时必须对全部 topics 做基线失效，
// 不能把相同版本解释为恢复或接管前的数据已被通知。
type StateChangeSnapshot struct {
	SourceEpoch       string               `json:"sourceEpoch"`
	RuntimeGeneration uint64               `json:"runtimeGeneration,string"`
	WorkspaceID       string               `json:"workspaceId"`
	Versions          []StateChangeVersion `json:"versions"`
}
