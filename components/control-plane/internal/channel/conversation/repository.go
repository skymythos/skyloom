package conversation

import (
	"context"
	"time"
)

type Repository interface {
	ReceiveEvent(context.Context, EventReceipt) (EventReceipt, error)
	SetReceiptState(context.Context, string, string, string, ReceiptState, string, time.Time) error
	GetThreadBinding(context.Context, ThreadLocator) (ThreadBinding, error)
	PutThreadBinding(context.Context, ThreadBinding) error
	GetChatBinding(context.Context, string, string, string) (ChatBinding, error)
	// PutChatBinding saves one chat binding under optimistic concurrency.
	// expectedRevision 0 creates the row and fails with ErrConflict when it
	// already exists; a non-zero value updates the row only while it still
	// carries that revision, so two administrators editing the same chat cannot
	// lose one another's write.
	PutChatBinding(ctx context.Context, value ChatBinding, expectedRevision uint64) error
	ListChatBindings(context.Context, string) ([]ChatBinding, error)
	// ListKnownSenders 返回工作区中已经发过消息的成员。同一 open_id 只出现一次。
	ListKnownSenders(context.Context, string) ([]KnownSender, error)
	DeleteChatBinding(context.Context, string, string, string) error
	BeginMessage(context.Context, MessageBinding) (MessageBinding, error)
	CompleteMessage(context.Context, string, string, string, string, string, time.Time) (MessageBinding, error)
	// FailMessage moves a pending message binding to failed after the
	// Workspace Agent port refused the submission for a non-rejection reason.
	FailMessage(context.Context, string, string, string, time.Time) error
	EnqueueOutbox(context.Context, Outbox) (Outbox, error)
	ClaimOutbox(context.Context, string, time.Time, time.Duration, int) ([]Outbox, error)
	MarkOutboxDelivered(context.Context, string, string, string, time.Time) error
	RetryOutbox(context.Context, string, string, string, time.Time, string, int) error
}
