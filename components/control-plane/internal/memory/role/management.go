package rolememory

import (
	"context"
	"errors"

	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// Selection 只有用于查找服务端事实的标识。受众、owner 和 project 不能由 HTTP 指定。
type Selection struct {
	AgentID        string    `json:"agentId"`
	Kind           EntryKind `json:"kind"`
	WorkspaceID    string    `json:"workspaceId,omitempty"`
	ConversationID string    `json:"conversationId,omitempty"`
}
type SelectionScopes interface {
	ResolveMemorySelection(context.Context, identity.Principal, Selection) (Scope, error)
}
type EditRequest struct {
	Selection
	EntryID          string `json:"entryId"`
	Title            string `json:"title"`
	Content          string `json:"content"`
	Disabled         bool   `json:"disabled"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	IdempotencyKey   string `json:"idempotencyKey"`
}

// ContributionStatus 只投影来源标识、摘要和处理状态，永不输出完成正文或模型候选。
type ContributionStatus struct {
	ID             string     `json:"id"`
	SessionID      string     `json:"sessionId"`
	InvocationID   string     `json:"invocationId"`
	ConversationID string     `json:"conversationId"`
	TurnID         string     `json:"turnId"`
	Phase          string     `json:"phase"`
	SourceDigest   string     `json:"sourceDigest"`
	SnapshotDigest string     `json:"snapshotDigest"`
	Release        ReleaseRef `json:"release"`
	EntryIDs       []string   `json:"entryIds"`
	Skipped        int        `json:"skipped"`
	Attempts       uint64     `json:"attempts"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

func (s *Contributions) Status(ctx context.Context, p identity.Principal, session, invocation string) (ContributionStatus, error) {
	if _, err := admitPrincipal(p); err != nil {
		return ContributionStatus{}, err
	}
	if !validIdentifier(session) || !validIdentifier(invocation) {
		return ContributionStatus{}, ErrInvalid
	}
	r, err := s.read(ctx, contributionID(p.SubjectID, invocation))
	if errors.Is(err, ErrNotFound) {
		return ContributionStatus{}, ErrNotFound
	}
	if err != nil {
		return ContributionStatus{}, err
	}
	if r.Source.Frame.OwnerID != p.SubjectID || r.Source.SessionID != session || r.Source.InvocationID != invocation {
		return ContributionStatus{}, ErrForbidden
	}
	if _, err = s.cfg.Store.prepare(ctx, p, ActionRead, contributionScope(r.Source)); err != nil {
		return ContributionStatus{}, err
	}
	return ContributionStatus{ID: r.ID, SessionID: session, InvocationID: invocation, ConversationID: r.Source.ConversationID, TurnID: r.Source.TurnID, Phase: r.Phase, SourceDigest: r.SourceDigest, SnapshotDigest: r.Source.SnapshotDigest, Release: r.Source.Frame.Release, EntryIDs: append([]string{}, r.EntryIDs...), Skipped: r.Skipped, Attempts: r.Attempts, UpdatedAt: r.UpdatedAt}, nil
}
