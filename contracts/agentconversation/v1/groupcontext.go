package agentconversationv1

import gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"

// GroupContextOperation 仅通过受管 Runner RPC 传递；不能接收浏览器自报应用回执。
type GroupContextOperation struct {
	Binding     gc.Binding   `json:"binding"`
	Snapshot    *gc.Snapshot `json:"snapshot,omitempty"`
	SnapshotID  string       `json:"snapshotId,omitempty"`
	GroupChatID string       `json:"groupChatId,omitempty"`
}
