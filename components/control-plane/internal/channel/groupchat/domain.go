// Package groupchat 拥有群消息共享权威；个人 Work、执行与私人记忆仍由原系统负责。
package groupchat

import (
	"context"
	"errors"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

var (
	ErrInvalid        = errors.New("groupchat.invalid")
	ErrForbidden      = errors.New("groupchat.forbidden")
	ErrNotFound       = errors.New("groupchat.not_found")
	ErrConflict       = errors.New("groupchat.conflict")
	ErrWaitingContext = errors.New("groupchat.waiting_context")
)

// BodyStore 复用 knowledge.SourceObjectStore；正文、日志事件与快照只存入受控对象存储。
type BodyStore interface {
	Put(context.Context, string, []byte, string) (string, error)
	Get(context.Context, string, int64) ([]byte, error)
}
type Group struct {
	CanonicalGroupChatID string   `json:"canonicalGroupChatId,omitempty"`
	CanonicalTopicID     string   `json:"canonicalTopicId,omitempty"`
	BoundWorkspaceID     string   `json:"boundWorkspaceId,omitempty"`
	SharedSandboxEnabled bool     `json:"sharedSandboxEnabled"`
	Topics               []Topic  `json:"topics"`
	ProjectionScope      string   `json:"projectionScope"`
	Members              []Member `json:"members"`
	ID                   string   `json:"groupChatId"`
	TopicID              string   `json:"topicId"`
	Name                 string   `json:"name"`
	OwnerID              string   `json:"ownerId"`
	AudienceRevision     int64    `json:"audienceRevision"`
	Generation           string   `json:"generation"`
	CommittedSeq         int64    `json:"committedSeq"`
	Membership           Member   `json:"membership"`
	Channel              *Channel `json:"channel,omitempty"`
}
type Member struct {
	UserID      string `json:"userId"`
	WorkspaceID string `json:"workspaceId"`
	Read        bool   `json:"read"`
	Write       bool   `json:"write"`
	HistoryFrom int64  `json:"historyFrom"`
}
type Channel struct {
	NamespaceID         string `json:"namespaceId,omitempty"`
	Provider            string `json:"provider"`
	InstallationID      string `json:"installationId"`
	ExternalGroupID     string `json:"externalGroupId"`
	ChatName            string `json:"chatName,omitempty"`
	ChannelKind         string `json:"channelKind,omitempty"`
	ConnectionID        string `json:"connectionId,omitempty"`
	AgentID             string `json:"agentId,omitempty"`
	IsPrimaryCollector  bool   `json:"isPrimaryCollector,omitempty"`
	GroupAllMsgVerified bool   `json:"groupAllMsgVerified,omitempty"`
	ExplicitLink        bool   `json:"explicitLink,omitempty"`
}

type GroupSettingsRequest struct {
	GroupChatID          string
	BoundWorkspaceID     *string
	SharedSandboxEnabled *bool
}

type SystemGroup struct {
	ID                   string
	TopicID              string
	Name                 string
	OwnerID              string
	BoundWorkspaceID     string
	SharedSandboxEnabled bool
	AudienceRevision     int64
	CommittedSeq         int64
	Channels             []Channel
}

type AgentGroupMessageRequest struct {
	GroupChatID       string
	ExternalThreadID  string
	AgentKind         string
	AgentID           string
	AgentDisplayName  string
	ExternalMessageID string
	Text              string
	IdempotencyKey    string
}

type AgentContextRequest struct {
	GroupChatID      string
	TopicID          string
	ExternalThreadID string
	AgentHistoryFrom int64
	AfterSeq         int64
	Limit            int
}
type CreateRequest struct {
	Name           string `json:"name"`
	WorkspaceID    string `json:"workspaceId"`
	IdempotencyKey string `json:"-"`
}
type MemberRequest struct {
	GroupChatID      string `json:"groupChatId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Member           Member `json:"member"`
}
type SendRequest struct {
	// ProgressExecutionID 由受信执行回传设置，并与最终消息的 outbox 一起提交。
	ProgressExecutionID string           `json:"-"`
	Content             []contentv1.Part `json:"-"`
	UIArtifacts         []gc.UIArtifact  `json:"-"`
	Publication         *Publication     `json:"-"`
	ExternalMessageID   string           `json:"-"`
	DeliveryChannel     *Channel         `json:"-"`
	GroupChatID         string           `json:"groupChatId"`
	TopicID             string           `json:"topicId"`
	Text                string           `json:"text"`
	ReplyTo             string           `json:"replyTo,omitempty"`
	ActorID             string           `json:"actorId,omitempty"`
	IdempotencyKey      string           `json:"-"`
}

// Publication 是可信 Work 发布器冻结的身份引用；不接受 HTTP 输入。
type Publication struct{ RootID, Kind, ID string }
type RevisionRequest struct {
	SendRequest
	MessageID        string `json:"messageId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Deleted          bool   `json:"deleted"`
}
type ReadRequest struct {
	// DiscussionOnly 仅供可信 Automation 入口；过滤控制命令和 Bot 输出后固定讨论。
	DiscussionOnly  bool
	CutoffMessageID string
	GroupChatID     string
	TopicID         string
	Generation      string
	AfterSeq        int64
	Limit           int
	CutoffSeq       *int64
}
type PrepareRequest struct {
	ReadRequest
	Binding gc.Binding
}
type SendResult struct {
	Event         gc.Event `json:"message"`
	DeliveryState string   `json:"deliveryState"`
	Replayed      bool     `json:"replayed"`
}

// Topic 是群内独立讨论，其日志 generation 和 seq 不与另一个供应商 thread 混用。
type Topic struct {
	ID               string `json:"topicId"`
	GroupChatID      string `json:"groupChatId"`
	ExternalThreadID string `json:"externalThreadId,omitempty"`
	Generation       string `json:"generation"`
	CommittedSeq     int64  `json:"committedSeq"`
}

// SendAgentRequest 仅由已验证原 Work/员工归属的完成发布器构造；浏览器不能声明发言者员工。
type SendAgentRequest struct {
	SendRequest
	EmployeeID string
}
