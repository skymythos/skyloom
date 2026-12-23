// Package groupcontext 定义共享聊天的受权投影合同，不授予执行或对象存储访问权限。
package groupcontext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

// Event 是不可变修订；Text 只通过已鉴权的读取返回，不写入 PG。
type UIArtifact struct {
	ToolCallID string          `json:"toolCallId"`
	Candidate  json.RawMessage `json:"candidate"`
}
type Event struct {
	// GroupCoverage 保留可信 IM 入口的接收范围；空值表示范围未知。
	GroupCoverage      string           `json:"groupCoverage,omitempty"`
	UIArtifacts        []UIArtifact     `json:"uiArtifacts,omitempty"`
	Content            []contentv1.Part `json:"content,omitempty"`
	ContentRevision    int64            `json:"contentRevision,omitempty"`
	Attachments        []Attachment     `json:"attachments,omitempty"`
	UnsupportedContent bool             `json:"unsupportedContent,omitempty"`
	ExternalAuthor     *ExternalAuthor  `json:"externalAuthor,omitempty"`
	MessageID          string           `json:"messageId"`
	Seq                int64            `json:"seq"`
	Revision           int64            `json:"revision"`
	SenderID           string           `json:"senderId"`
	ActorID            string           `json:"actorId,omitempty"`
	TargetActorID      string           `json:"targetActorId,omitempty"`
	ReplyTo            string           `json:"replyTo,omitempty"`
	Source             string           `json:"source"`
	Deleted            bool             `json:"deleted"`
	Text               string           `json:"text"`
	Digest             string           `json:"digest"`
}

// MarshalJSON 保留 Content 缺失与显式空正文的区别。
func (e Event) MarshalJSON() ([]byte, error) {
	type eventJSON Event
	var content *[]contentv1.Part
	if e.Content != nil {
		content = &e.Content
	}
	return json.Marshal(struct {
		Content *[]contentv1.Part `json:"content,omitempty"`
		*eventJSON
	}{Content: content, eventJSON: (*eventJSON)(&e)})
}

// ExternalAuthor 来自验签后的 IM 入口，不是 Fusion 用户，也不授予执行权限。
// Subject 是此应用命名空间内的供应商身份；不按昵称或跨应用 open_id 合并成员。
type ExternalAuthor struct {
	Provider string `json:"provider"`
	TenantID string `json:"tenantId"`
	AppID    string `json:"appId"`
	Subject  string `json:"subject"`
}

func (e Event) AuthorLabel() string {
	if e.ExternalAuthor != nil {
		return e.ExternalAuthor.Provider + ":" + e.ExternalAuthor.Subject
	}
	return e.SenderID
}

// Page 的 coveredThrough 证明包括不可见区间的服务端扫描范围；不等于全员已读。
type Page struct {
	// DeliveryStates 是独立动态投递元数据，不属于Event/快照摘要或Runner同步水位。
	DeliveryStates   map[string]string `json:"deliveryStates"`
	GroupChatID      string            `json:"groupChatId"`
	TopicID          string            `json:"topicId"`
	Generation       string            `json:"generation"`
	AudienceRevision int64             `json:"audienceRevision"`
	ProjectionScope  string            `json:"projectionScope"`
	AfterSeq         int64             `json:"afterSeq"`
	CoveredThrough   int64             `json:"coveredThrough"`
	CommittedSeq     int64             `json:"committedSeq"`
	Events           []Event           `json:"events"`
}

// Snapshot 固定截止水位和有效修订；摘要覆盖为零时仅使用原文引用，不伪造摘要。
type MessageReference struct {
	MessageID string `json:"messageId"`
	Revision  int64  `json:"revision"`
	Seq       int64  `json:"seq"`
	Digest    string `json:"digest"`
}

type Snapshot struct {
	// CoverageGaps 在压缩前汇总，避免历史消息变为摘要后丢失接收限制。
	CoverageGaps      []string           `json:"coverageGaps,omitempty"`
	MaterialMessages  []MaterialMessage  `json:"materialMessages,omitempty"`
	Summary           string             `json:"summary,omitempty"`
	SummaryPolicy     string             `json:"summaryPolicy,omitempty"`
	SummaryReferences []MessageReference `json:"summaryReferences,omitempty"`
	SnapshotID        string             `json:"snapshotId"`
	GroupChatID       string             `json:"groupChatId"`
	TopicID           string             `json:"topicId"`
	Generation        string             `json:"generation"`
	AudienceRevision  int64              `json:"audienceRevision"`
	ProjectionScope   string             `json:"projectionScope"`
	CutoffSeq         int64              `json:"cutoffSeq"`
	HistoryFrom       int64              `json:"historyFrom"`
	SummaryThrough    int64              `json:"summaryThrough"`
	Messages          []Event            `json:"messages"`
	Digest            string             `json:"digest"`
}

// Binding 由可信运行入口绑定；runtimeGeneration 必须来自注册实例，不能采信浏览器。
type Binding struct {
	OwnerID           string `json:"ownerId"`
	ConsumerID        string `json:"consumerId"`
	RuntimeGeneration string `json:"runtimeGeneration"`
}

// Ack 仅在本地事务提交后产生；服务端仍核对准备记录、授权与实例围栏。
type Ack struct {
	Binding
	SnapshotID       string `json:"snapshotId"`
	GroupChatID      string `json:"groupChatId"`
	TopicID          string `json:"topicId"`
	Generation       string `json:"generation"`
	AudienceRevision int64  `json:"audienceRevision"`
	AppliedSeq       int64  `json:"appliedSeq"`
	Digest           string `json:"digest"`
}

func Digest(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

// SnapshotDigest 排除派生 ID 与 digest，自相同范围/水位得到一致标识。
func SnapshotDigest(s Snapshot) string {
	s.SnapshotID = ""
	s.Digest = ""
	b, _ := json.Marshal(s)
	return Digest(b)
}
func Acknowledge(s Snapshot, b Binding) Ack {
	return Ack{Binding: b, SnapshotID: s.SnapshotID, GroupChatID: s.GroupChatID, TopicID: s.TopicID, Generation: s.Generation, AudienceRevision: s.AudienceRevision, AppliedSeq: s.CutoffSeq, Digest: s.Digest}
}
