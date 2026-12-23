package workspaceagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type MemoryEvidenceDelivery struct {
	WorkspaceID    string
	ProjectID      string
	CreatedAt      time.Time
	ID             string
	TurnID         string
	UserID         string
	ConversationID string
	Attempts       uint
}

type MemoryEvidenceOutbox interface {
	ClaimMemoryEvidence(context.Context, string, uint, time.Duration, time.Time) ([]MemoryEvidenceDelivery, error)
	CompleteMemoryEvidence(context.Context, string, string, time.Time) error
	RetryMemoryEvidence(context.Context, string, string, string, time.Time, bool) error
}

type MemoryEvidenceRelay struct {
	since       time.Time
	outbox      MemoryEvidenceOutbox
	memory      personalmemory.Service
	owner       string
	lease       time.Duration
	maxAttempts uint
	now         func() time.Time
}

func NewMemoryEvidenceRelay(outbox MemoryEvidenceOutbox, memory personalmemory.Service, owner string) (*MemoryEvidenceRelay, error) {
	owner = strings.TrimSpace(owner)
	if outbox == nil || memory == nil || owner == "" {
		return nil, ErrInvalid
	}
	return &MemoryEvidenceRelay{outbox: outbox, memory: memory, owner: owner, lease: time.Minute, maxAttempts: 8, now: func() time.Time { return time.Now().UTC() }}, nil
}

func (r *MemoryEvidenceRelay) RunOnce(ctx context.Context, limit uint) (int, error) {
	if limit == 0 {
		limit = 20
	}
	deliveries, err := r.outbox.ClaimMemoryEvidence(ctx, r.owner, limit, r.lease, r.now())
	if err != nil {
		return 0, err
	}
	processed := 0
	var runErr error
	for _, delivery := range deliveries {
		if !r.since.IsZero() && delivery.CreatedAt.Before(r.since) {
			if err = r.outbox.CompleteMemoryEvidence(ctx, delivery.ID, r.owner, r.now()); err != nil {
				runErr = errors.Join(runErr, err)
			}
			continue
		}
		_, err = r.memory.CaptureEvidence(ctx, identity.Principal{SubjectID: delivery.UserID, Status: identity.UserActive}, personalmemory.CaptureEvidenceRequest{WorkspaceID: delivery.WorkspaceID, ProjectID: delivery.ProjectID, IdempotencyKey: "workspace-agent-turn:" + delivery.TurnID, Scope: personalmemory.ScopeConversation, ScopeID: delivery.ConversationID, Title: "Workspace Agent turn", Source: personalmemory.Source{Kind: "conversation_ref", Label: delivery.TurnID, URI: "conversation:" + delivery.ConversationID + "/turn:" + delivery.TurnID}})
		if errors.Is(err, personalmemory.ErrForbidden) || errors.Is(err, ErrNotFound) {
			err = nil
		}
		if err == nil {
			err = r.outbox.CompleteMemoryEvidence(ctx, delivery.ID, r.owner, r.now())
			if err == nil {
				processed++
				continue
			}
		}
		dead := delivery.Attempts+1 >= r.maxAttempts
		retryAt := r.now().Add(time.Second * time.Duration(1<<min(delivery.Attempts+1, 6)))
		if retryErr := r.outbox.RetryMemoryEvidence(ctx, delivery.ID, r.owner, fmt.Sprint(err), retryAt, dead); retryErr != nil {
			runErr = errors.Join(runErr, retryErr)
		} else {
			runErr = errors.Join(runErr, err)
		}
	}
	return processed, runErr
}

func (r *MemoryEvidenceRelay) Run(ctx context.Context, interval time.Duration, limit uint, onError func(error)) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := r.RunOnce(ctx, limit); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func boundedEvidenceText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return value
}

func (r *MemoryEvidenceRelay) SetMemoryEpoch(since time.Time) { r.since = since }
