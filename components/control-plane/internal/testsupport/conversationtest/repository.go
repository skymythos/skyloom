package conversationtest

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
)

type MemoryRepository struct {
	mu       sync.Mutex
	receipts map[string]conversation.EventReceipt
	threads  map[string]conversation.ThreadBinding
	chats    map[string]conversation.ChatBinding
	messages map[string]conversation.MessageBinding
	outbox   map[string]conversation.Outbox
	dedupe   map[string]string
	progress map[string]memoryProgressCard
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		receipts: map[string]conversation.EventReceipt{},
		threads:  map[string]conversation.ThreadBinding{},
		chats:    map[string]conversation.ChatBinding{},
		messages: map[string]conversation.MessageBinding{},
		outbox:   map[string]conversation.Outbox{},
		dedupe:   map[string]string{},
		progress: map[string]memoryProgressCard{},
	}
}

func chatKey(provider, tenant, chatID string) string {
	return provider + "\x00" + tenant + "\x00" + chatID
}

func (repository *MemoryRepository) GetChatBinding(_ context.Context, provider, tenant, chatID string) (conversation.ChatBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	value, ok := repository.chats[chatKey(provider, tenant, chatID)]
	if !ok {
		return conversation.ChatBinding{}, conversation.ErrNotFound
	}
	return value, nil
}

func (repository *MemoryRepository) PutChatBinding(_ context.Context, value conversation.ChatBinding, expectedRevision uint64) error {
	if !value.Valid() {
		return conversation.ErrInvalid
	}
	value = value.Normalized()
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := chatKey(value.Provider, value.TenantID, value.ExternalChatID)
	prior, ok := repository.chats[key]
	switch {
	case expectedRevision == 0:
		if ok {
			return conversation.ErrConflict
		}
		value.Revision = 1
	case !ok || prior.Revision != expectedRevision:
		return conversation.ErrConflict
	default:
		value.CreatedAt = prior.CreatedAt
		value.Revision = prior.Revision + 1
	}
	repository.chats[key] = value
	return nil
}

func (repository *MemoryRepository) ListChatBindings(_ context.Context, workspaceID string) ([]conversation.ChatBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	values := []conversation.ChatBinding{}
	for _, value := range repository.chats {
		if value.WorkspaceID == workspaceID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		return values[i].CreatedAt.Before(values[j].CreatedAt) || values[i].CreatedAt.Equal(values[j].CreatedAt) && values[i].ExternalChatID < values[j].ExternalChatID
	})
	return values, nil
}

func (repository *MemoryRepository) ListKnownSenders(_ context.Context, workspaceID string) ([]conversation.KnownSender, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	seen := map[string]conversation.KnownSender{}
	for _, message := range repository.messages {
		if message.WorkspaceID != workspaceID || strings.TrimSpace(message.SenderExternalID) == "" {
			continue
		}
		key := message.Provider + "\x00" + message.TenantID + "\x00" + message.SenderExternalID
		seen[key] = conversation.KnownSender{Provider: message.Provider, TenantID: message.TenantID, ExternalUserID: message.SenderExternalID}
	}
	values := make([]conversation.KnownSender, 0, len(seen))
	for _, value := range seen {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].Provider != values[j].Provider {
			return values[i].Provider < values[j].Provider
		}
		if values[i].TenantID != values[j].TenantID {
			return values[i].TenantID < values[j].TenantID
		}
		return values[i].ExternalUserID < values[j].ExternalUserID
	})
	return values, nil
}

func (repository *MemoryRepository) DeleteChatBinding(_ context.Context, provider, tenant, chatID string) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := chatKey(provider, tenant, chatID)
	if _, ok := repository.chats[key]; !ok {
		return conversation.ErrNotFound
	}
	delete(repository.chats, key)
	return nil
}

func receiptKey(provider, tenant, eventID string) string {
	return provider + "\x00" + tenant + "\x00" + eventID
}

func threadKey(value conversation.ThreadLocator) string {
	return value.Provider + "\x00" + value.TenantID + "\x00" + value.ExternalChatID + "\x00" + value.ExternalThreadID
}

func messageKey(provider, tenant, messageID string) string {
	return provider + "\x00" + tenant + "\x00" + messageID
}

func (repository *MemoryRepository) ReceiveEvent(_ context.Context, receipt conversation.EventReceipt) (conversation.EventReceipt, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := receiptKey(receipt.Provider, receipt.TenantID, receipt.EventID)
	if existing, ok := repository.receipts[key]; ok {
		if existing.PayloadSHA256 != receipt.PayloadSHA256 {
			return conversation.EventReceipt{}, conversation.ErrIdempotencyConflict
		}
		return existing, nil
	}
	repository.receipts[key] = receipt
	return receipt, nil
}

func (repository *MemoryRepository) SetReceiptState(_ context.Context, provider, tenant, eventID string, state conversation.ReceiptState, failure string, now time.Time) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := receiptKey(provider, tenant, eventID)
	receipt, ok := repository.receipts[key]
	if !ok {
		return conversation.ErrNotFound
	}
	receipt.State, receipt.FailureCode, receipt.UpdatedAt = state, failure, now.UTC()
	repository.receipts[key] = receipt
	return nil
}

func (repository *MemoryRepository) GetThreadBinding(_ context.Context, locator conversation.ThreadLocator) (conversation.ThreadBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	binding, ok := repository.threads[threadKey(locator)]
	if !ok {
		return conversation.ThreadBinding{}, conversation.ErrNotFound
	}
	return binding, nil
}

func (repository *MemoryRepository) PutThreadBinding(_ context.Context, binding conversation.ThreadBinding) error {
	if !binding.Valid() {
		return conversation.ErrInvalid
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := threadKey(conversation.ThreadLocator{Provider: binding.Provider, TenantID: binding.TenantID, ExternalChatID: binding.ExternalChatID, ExternalThreadID: binding.ExternalThreadID})
	if prior, ok := repository.threads[key]; ok {
		binding.CreatedAt = prior.CreatedAt
	}
	repository.threads[key] = binding
	return nil
}

func (repository *MemoryRepository) BeginMessage(_ context.Context, binding conversation.MessageBinding) (conversation.MessageBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := messageKey(binding.Provider, binding.TenantID, binding.ExternalMessageID)
	if existing, ok := repository.messages[key]; ok {
		if existing.EventID != binding.EventID || existing.SubmitKey != binding.SubmitKey {
			return conversation.MessageBinding{}, conversation.ErrIdempotencyConflict
		}
		if existing.State == conversation.MessageFailed {
			existing.State, existing.UpdatedAt = conversation.MessagePending, binding.UpdatedAt.UTC()
			repository.messages[key] = existing
		}
		return existing, nil
	}
	repository.messages[key] = binding
	return binding, nil
}

func (repository *MemoryRepository) DeliveryActor(_ context.Context, provider, tenantID, conversationID, turnID string) (string, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	for _, message := range repository.messages {
		if message.Provider == provider && message.TenantID == tenantID && message.ConversationID == conversationID && message.TurnID == turnID && message.State == conversation.MessageSubmitted {
			return message.SenderExternalID, nil
		}
	}
	return "", conversation.ErrNotFound
}

func (repository *MemoryRepository) FailMessage(_ context.Context, provider, tenant, messageID string, now time.Time) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := messageKey(provider, tenant, messageID)
	binding, ok := repository.messages[key]
	if !ok {
		return conversation.ErrNotFound
	}
	if binding.State != conversation.MessagePending {
		return conversation.ErrIdempotencyConflict
	}
	binding.State, binding.UpdatedAt = conversation.MessageFailed, now.UTC()
	repository.messages[key] = binding
	return nil
}

func (repository *MemoryRepository) CompleteMessage(_ context.Context, provider, tenant, messageID, conversationID, turnID string, now time.Time) (conversation.MessageBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := messageKey(provider, tenant, messageID)
	binding, ok := repository.messages[key]
	if !ok {
		return conversation.MessageBinding{}, conversation.ErrNotFound
	}
	if binding.State != conversation.MessagePending {
		if binding.ConversationID == conversationID && binding.TurnID == turnID && binding.State == conversation.MessageSubmitted {
			return binding, nil
		}
		return conversation.MessageBinding{}, conversation.ErrIdempotencyConflict
	}
	binding.State, binding.ConversationID, binding.TurnID, binding.UpdatedAt = conversation.MessageSubmitted, conversationID, turnID, now.UTC()
	repository.messages[key] = binding
	return binding, nil
}

func (repository *MemoryRepository) HasReceipt(provider, tenant, eventID string) bool {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	_, ok := repository.receipts[receiptKey(provider, tenant, eventID)]
	return ok
}

func (repository *MemoryRepository) OutboxByKey(key string) (conversation.Outbox, bool) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	v, ok := repository.outbox[key]
	return v, ok
}

func (repository *MemoryRepository) OutboxCount() int {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	return len(repository.outbox)
}
