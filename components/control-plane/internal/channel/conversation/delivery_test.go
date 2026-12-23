package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type failingSender struct{ err error }

func (sender failingSender) SendOutbox(context.Context, conversation.Outbox) error { return sender.err }

// last_error is read by operators (Console, log exports), so the provider's own
// error text never lands there raw: a Lark SDK error embeds the request URL and
// may carry the tenant access token.
func TestDeliveryFailureDoesNotPersistProviderSecrets(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	now := time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)
	if _, err := repository.EnqueueOutbox(t.Context(), conversation.Outbox{ID: "outbox-1", DedupeKey: "dedupe-1", Kind: conversation.OutboxKindAssistantReply, Payload: []byte("{}"), State: conversation.OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	sender := failingSender{err: errors.New("post https://open.feishu.cn/open-apis/im/v1/messages?tenant_access_token=t-abc123 failed: 401\nrequest-id: 42")}
	worker, err := imgateway.NewDeliveryWorker(repository, sender, "worker-a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker.RunOnce(t.Context())
	claimed, err := repository.ClaimOutbox(t.Context(), "worker-b", time.Now().UTC().Add(time.Hour), time.Minute, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claimed=%#v err=%v", claimed, err)
	}
	if claimed[0].LastError != "delivery failed: provider error (details withheld)" {
		t.Fatalf("last error=%q", claimed[0].LastError)
	}
	// An error without a secret marker is still kept single-line and bounded, so
	// a multi-line provider dump cannot fill the column.
	if err = repository.MarkOutboxDelivered(t.Context(), claimed[0].ID, "worker-b", claimed[0].LeaseToken, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.EnqueueOutbox(t.Context(), conversation.Outbox{ID: "outbox-2", DedupeKey: "dedupe-2", Kind: conversation.OutboxKindAssistantReply, Payload: []byte("{}"), State: conversation.OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	plain := failingSender{err: errors.New("connection reset by peer\nstack: ...")}
	worker, err = imgateway.NewDeliveryWorker(repository, plain, "worker-c", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker.RunOnce(t.Context())
	claimed, err = repository.ClaimOutbox(t.Context(), "worker-d", time.Now().UTC().Add(2*time.Hour), time.Minute, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claimed=%#v err=%v", claimed, err)
	}
	if claimed[0].LastError != "delivery failed: connection reset by peer" || strings.Contains(claimed[0].LastError, "\n") {
		t.Fatalf("last error=%q", claimed[0].LastError)
	}
}
