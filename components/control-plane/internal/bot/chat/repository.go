package workspaceagent

import (
	"context"
	"time"
)

// Repository separates durable queue semantics from the model executor. Every
// mutation after Claim is fenced by the lease token.
type Repository interface {
	Accept(context.Context, AcceptRequest) (Acceptance, error)
	// FindAcceptance 的会话类型用于选择存储；同一存储内保留已存在的幂等结果，由 Service 判定类型冲突。
	FindAcceptance(context.Context, string, string, string, ConversationType) (Acceptance, error)
	ListConversations(context.Context, string, string, ConversationType) ([]Conversation, error)
	GetConversationBinding(context.Context, string, string) (Conversation, error)
	GetConversation(context.Context, string, string, string) (ConversationDetail, error)
	RenameConversation(context.Context, string, string, string, string, time.Time) (Conversation, error)
	DeleteConversation(context.Context, string, string, string, time.Time) error
	SubscribeEvents(context.Context, string, string, string, uint64) (EventSubscription, error)
	Cancel(context.Context, string, string, string, string, uint64, time.Time) (Turn, Event, error)
	LeaseActive(context.Context, Lease) (bool, error)
	Claim(context.Context, ClaimRequest) (Lease, error)
	Renew(context.Context, Lease, time.Duration) (Lease, error)
	Apply(context.Context, Lease, Update) (Lease, Event, error)
}
