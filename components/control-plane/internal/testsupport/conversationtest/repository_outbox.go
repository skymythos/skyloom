package conversationtest

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
)

func (repository *MemoryRepository) EnqueueOutbox(_ context.Context, outbox conversation.Outbox) (conversation.Outbox, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if id, ok := repository.dedupe[outbox.DedupeKey]; ok {
		return repository.outbox[id], nil
	}
	repository.outbox[outbox.ID] = outbox
	repository.dedupe[outbox.DedupeKey] = outbox.ID
	return outbox, nil
}

func (repository *MemoryRepository) ClaimOutbox(_ context.Context, worker string, now time.Time, ttl time.Duration, limit int) ([]conversation.Outbox, error) {
	return repository.claimOutboxScope(worker, now, ttl, limit, "", "")
}

func (repository *MemoryRepository) ClaimChannelOutbox(_ context.Context, worker string, now time.Time, ttl time.Duration, limit int, provider, tenant string) ([]conversation.Outbox, error) {
	if provider == "" || tenant == "" {
		return nil, conversation.ErrInvalid
	}
	return repository.claimOutboxScope(worker, now, ttl, limit, provider, tenant)
}

func outboxMatchesScopeAndEligible(value conversation.Outbox, now time.Time, provider, tenant string) bool {
	if provider != "" {
		var payload conversation.OutboxPayload
		if json.Unmarshal(value.Payload, &payload) != nil || payload.Provider != provider || payload.TenantID != tenant {
			return false
		}
	}
	if value.State == conversation.OutboxQueued && !value.AvailableAt.After(now) {
		return true
	}
	return value.State == conversation.OutboxLeased && value.LeaseUntil != nil && !value.LeaseUntil.After(now)
}

func (repository *MemoryRepository) sortedOutboxLocked() []conversation.Outbox {
	values := make([]conversation.Outbox, 0, len(repository.outbox))
	for _, value := range repository.outbox {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		return values[i].AvailableAt.Before(values[j].AvailableAt) || values[i].AvailableAt.Equal(values[j].AvailableAt) && values[i].ID < values[j].ID
	})
	return values
}

func (repository *MemoryRepository) claimOutboxScope(worker string, now time.Time, ttl time.Duration, limit int, provider, tenant string) ([]conversation.Outbox, error) {
	if worker == "" || ttl <= 0 || limit <= 0 {
		return nil, conversation.ErrInvalid
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	claimed := make([]conversation.Outbox, 0, limit)
	for _, value := range repository.sortedOutboxLocked() {
		if !outboxMatchesScopeAndEligible(value, now, provider, tenant) {
			continue
		}
		until := now.Add(ttl).UTC()
		value.State, value.Attempts, value.LeaseOwner, value.LeaseToken, value.LeaseUntil, value.UpdatedAt = conversation.OutboxLeased, value.Attempts+1, worker, conversation.NewLeaseToken(value.ID, worker, now), &until, now.UTC()
		repository.outbox[value.ID] = value
		claimed = append(claimed, value)
		if len(claimed) == limit {
			break
		}
	}
	return claimed, nil
}

func (repository *MemoryRepository) MarkOutboxDelivered(_ context.Context, id, worker, token string, now time.Time) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	value, ok := repository.outbox[id]
	if !ok {
		return conversation.ErrNotFound
	}
	if value.State != conversation.OutboxLeased || value.LeaseOwner != worker || value.LeaseToken != token {
		return conversation.ErrLeaseLost
	}
	value.State, value.UpdatedAt, value.DeliveredAt, value.LeaseOwner, value.LeaseToken, value.LeaseUntil = conversation.OutboxDelivered, now.UTC(), new(now.UTC()), "", "", nil
	repository.outbox[id] = value
	return nil
}

func (repository *MemoryRepository) RetryOutbox(_ context.Context, id, worker, token string, retryAt time.Time, reason string, maxAttempts int) error {
	if maxAttempts < 1 {
		return conversation.ErrInvalid
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	value, ok := repository.outbox[id]
	if !ok {
		return conversation.ErrNotFound
	}
	if value.State != conversation.OutboxLeased || value.LeaseOwner != worker || value.LeaseToken != token {
		return conversation.ErrLeaseLost
	}
	value.LastError, value.UpdatedAt, value.LeaseOwner, value.LeaseToken, value.LeaseUntil = reason, time.Now().UTC(), "", "", nil
	if value.Attempts >= maxAttempts {
		value.State, value.DeadLetteredAt = conversation.OutboxDeadLetter, new(value.UpdatedAt)
	} else {
		value.State, value.AvailableAt = conversation.OutboxQueued, retryAt.UTC()
	}
	repository.outbox[id] = value
	return nil
}

type memoryProgressCard struct {
	CardMessageID string
	Digest        string
	Sequence      uint64
	Terminal      bool
	EnqueuedAt    time.Time
}

func progressKeyOf(key conversation.ProgressKey) string {
	return key.Provider + "\x00" + key.TenantID + "\x00" + key.TurnID
}

func (repository *MemoryRepository) UpsertProgress(_ context.Context, snapshot conversation.ProgressSnapshot, now time.Time, throttle time.Duration) (conversation.Outbox, bool, error) {
	if !snapshot.Valid() || throttle < 0 {
		return conversation.Outbox{}, false, conversation.ErrInvalid
	}
	payload, err := json.Marshal(conversation.OutboxPayload{
		Provider: snapshot.Locator.Provider, TenantID: snapshot.Locator.TenantID,
		ExternalChatID: snapshot.Locator.ExternalChatID, ExternalThreadID: snapshot.Locator.ExternalThreadID,
		ConversationID: snapshot.ConversationID, TurnID: snapshot.TurnID,
		Card: &snapshot.Card, Sequence: snapshot.Sequence,
	})
	if err != nil {
		return conversation.Outbox{}, false, conversation.ErrInvalid
	}
	now = now.UTC()
	terminal := snapshot.Card.Terminal()
	digest := snapshot.Card.Digest()
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := progressKeyOf(snapshot.Key())
	card := repository.progress[key]
	if card.Terminal || card.Digest == digest {
		return conversation.Outbox{}, false, nil
	}
	if !terminal && !card.EnqueuedAt.IsZero() && card.EnqueuedAt.Add(throttle).After(now) {
		return conversation.Outbox{}, false, nil
	}
	card.Digest, card.Sequence, card.Terminal, card.EnqueuedAt = digest, snapshot.Sequence, terminal, now
	repository.progress[key] = card
	dedupe := conversation.ProgressDedupeKey(snapshot.Locator, snapshot.TurnID)
	value, ok := repository.outbox[dedupe]
	if !ok {
		value = conversation.Outbox{ID: dedupe, DedupeKey: dedupe, Kind: conversation.OutboxKindProgress, CreatedAt: now}
	}
	value.Payload, value.Kind, value.State, value.Attempts, value.AvailableAt, value.UpdatedAt = payload, conversation.OutboxKindProgress, conversation.OutboxQueued, 0, now, now
	value.LeaseOwner, value.LeaseToken, value.LeaseUntil, value.LastError, value.DeliveredAt, value.DeadLetteredAt = "", "", nil, "", nil, nil
	repository.outbox[dedupe] = value
	repository.dedupe[dedupe] = dedupe
	return value, true, nil
}

func (repository *MemoryRepository) ProgressCardMessageID(_ context.Context, key conversation.ProgressKey) (string, error) {
	if !key.Valid() {
		return "", conversation.ErrInvalid
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	card, ok := repository.progress[progressKeyOf(key)]
	if !ok {
		return "", conversation.ErrNotFound
	}
	return card.CardMessageID, nil
}

func (repository *MemoryRepository) RecordProgressCardMessageID(_ context.Context, key conversation.ProgressKey, messageID string, now time.Time) error {
	if !key.Valid() || strings.TrimSpace(messageID) == "" {
		return conversation.ErrInvalid
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	card, ok := repository.progress[progressKeyOf(key)]
	if !ok {
		return conversation.ErrNotFound
	}
	if card.CardMessageID == "" {
		card.CardMessageID = messageID
		repository.progress[progressKeyOf(key)] = card
	}
	return nil
}

var (
	_ conversation.ProgressWriter    = (*MemoryRepository)(nil)
	_ conversation.ProgressCardStore = (*MemoryRepository)(nil)
)
