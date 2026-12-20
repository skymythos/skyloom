package automation

import gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"

// MessageOrigin 只由可信消息入口构造；随 Run 原子保存，不携带凭据或改变执行身份。
type MessageOrigin struct {
	AppID         string             `json:"appId,omitempty"`
	Provider      string             `json:"provider"`
	ConnectionID  string             `json:"connectionId"`
	TenantID      string             `json:"tenantId"`
	ChatID        string             `json:"chatId"`
	RootMessageID string             `json:"rootMessageId"`
	MessageID     string             `json:"messageId"`
	Group         bool               `json:"group,omitempty"`
	Context       *DiscussionContext `json:"context,omitempty"`
}

// DiscussionContext 引用群讨论的固定快照；正文通过本次输入交给执行节点。
type DiscussionContext struct {
	Root        *gc.MessageReference `json:"root,omitempty"`
	RootTopicID string               `json:"rootTopicId,omitempty"`
	GroupID     string               `json:"groupId"`
	TopicID     string               `json:"topicId"`
	SnapshotID  string               `json:"snapshotId"`
	Digest      string               `json:"digest"`
}
