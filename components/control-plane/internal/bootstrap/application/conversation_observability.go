package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type observabilityLocalSource interface {
	PendingObservability(context.Context, string) ([]api.ObservabilitySnapshot, error)
	AckObservability(context.Context, string, api.ObservabilitySnapshot) error
	GetObservabilityBinding(context.Context, string, string, string) (api.ObservabilityBinding, error)
}

type observabilityRunSource interface {
	ApplySourceSnapshot(context.Context, string, api.ObservabilitySnapshot) (observabilityrun.Run, error)
	Query(context.Context, observabilityrun.Query) (observabilityrun.Page, error)
}

type observabilityRunDetailReader interface {
	GetObservabilityRun(context.Context, string, string) (remotetask.ObservabilityRunDetail, error)
}

type conversationObservability struct {
	local      observabilityLocalSource
	principals collaborationPrincipals
	runs       observabilityRunSource
	detail     observabilityRunDetailReader
	page       map[string]int
}

// runConversationObservability 扫描现有运行 PDE；失败快照保留给 SQLite outbox 重试。
func runConversationObservability(ctx context.Context, owners collaborationOwners, collector conversationObservability) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastFailure := ""
	for {
		stage, err := collectConversationObservability(ctx, owners, &collector)
		if ctx.Err() != nil {
			return
		}
		lastFailure = observeConversationObservability(slog.Default(), lastFailure, stage, err)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func observeConversationObservability(logger *slog.Logger, previous, stage string, err error) string {
	if err == nil {
		if previous != "" {
			logger.Info("conversation observability collection recovered", "previous_failure", previous)
		}
		return ""
	}
	kind := "dependency_failure"
	if errors.Is(err, context.DeadlineExceeded) {
		kind = "timeout"
	} else if errors.Is(err, context.Canceled) {
		kind = "canceled"
	} else if errors.Is(err, observabilityrun.ErrSourceConflict) {
		kind = "scope_conflict"
	} else if errors.Is(err, observabilityrun.ErrInvalidSource) {
		kind = "invalid_source"
	}
	failure := stage + ":" + kind
	if failure != previous {
		logger.Warn("conversation observability collection failed; snapshots retained for retry", "stage", stage, "failure_kind", kind)
	}
	return failure
}

func collectConversationObservability(ctx context.Context, owners collaborationOwners, c *conversationObservability) (string, error) {
	if pending, ok := c.runs.(interface{ FlushPendingFacts(context.Context) error }); ok {
		if err := pending.FlushPendingFacts(ctx); err != nil {
			return "flush_pending_statistics", err
		}
	}
	records, err := owners.ListPersonalEnvironments(ctx)
	if err != nil {
		return "list_environments", err
	}
	// RPC 仅访问运行机器；已有 PG 明细的补刷不依赖机器是否仍在运行。
	byOwner := map[string]bool{}
	for _, record := range records {
		byOwner[record.UserID] = byOwner[record.UserID] || record.DeletedAt == nil && record.DesiredState == developmentenvironment.DesiredRunning
	}
	var joined error
	for user, sourceEnabled := range byOwner {
		if err := ctx.Err(); err != nil {
			return "collect_sources", errors.Join(joined, err)
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		joined = errors.Join(joined, c.collectOwner(callCtx, user, sourceEnabled))
		cancel()
	}
	return "collect_sources", joined
}

func (c *conversationObservability) collectOwner(ctx context.Context, user string, sourceEnabled bool) error {
	principal, err := c.principals.ResolveActivePrincipal(ctx, user)
	if err != nil || principal.SubjectID != user || principal.Status != iam.UserActive || principal.IsService() {
		return observabilityrun.ErrSourceConflict
	}
	var sourceErr error
	if sourceEnabled {
		sourceErr = c.collectOwnerSnapshots(ctx, principal)
	}
	return errors.Join(sourceErr, c.refreshOwnerDetails(ctx, principal))
}

func (c *conversationObservability) collectOwnerSnapshots(ctx context.Context, principal iam.Principal) error {
	ctx = executionenvironment.WithMachine(ctx, "")
	items, err := c.local.PendingObservability(ctx, principal.SubjectID)
	if err != nil {
		return err
	}
	var joined error
	for _, item := range items {
		if ctx.Err() != nil {
			return errors.Join(joined, ctx.Err())
		}
		joined = errors.Join(joined, c.applyOwnerSnapshot(ctx, principal, item))
	}
	return joined
}

func (c *conversationObservability) applyOwnerSnapshot(ctx context.Context, principal iam.Principal, item api.ObservabilitySnapshot) error {
	if !principal.CanAccessWorkspace(item.WorkspaceID) {
		return observabilityrun.ErrSourceConflict
	}
	binding, err := c.local.GetObservabilityBinding(ctx, principal.SubjectID, item.WorkspaceID, item.ConversationID)
	if err != nil {
		return err
	}
	if binding.ConversationID != item.ConversationID || binding.WorkspaceID != item.WorkspaceID || binding.UserID != principal.SubjectID || binding.Type != string(workspaceagent.ConversationTypeAgentSession) {
		return observabilityrun.ErrSourceConflict
	}
	if _, err = c.runs.ApplySourceSnapshot(ctx, principal.SubjectID, item); err != nil {
		return err
	}
	return c.local.AckObservability(ctx, principal.SubjectID, item)
}

// refreshOwnerDetails 每轮至多查询 20 个索引及 4 个明细，页面游标防止老条目阻塞后续 Run。
func (c *conversationObservability) refreshOwnerDetails(ctx context.Context, principal iam.Principal) error {
	if c.detail == nil || c.runs == nil {
		return nil
	}
	if c.page == nil {
		c.page = map[string]int{}
	}
	var joined error
	seen := map[string]bool{}
	for _, ws := range appendWorkspaceMemberships(principal) {
		if seen[ws] || !principal.CanAccessWorkspace(ws) {
			continue
		}
		seen[ws] = true
		joined = errors.Join(joined, c.refreshWorkspaceDetails(ctx, principal.SubjectID, ws))
	}
	return joined
}

func appendWorkspaceMemberships(principal iam.Principal) []string {
	ids := append([]string(nil), principal.WorkspaceIDs...)
	for _, membership := range principal.Memberships {
		ids = append(ids, membership.WorkspaceID)
	}
	return ids
}

func (c *conversationObservability) refreshWorkspaceDetails(ctx context.Context, owner, ws string) error {
	key := owner + "\x00" + ws
	now := time.Now().UTC()
	query := observabilityrun.Query{WorkspaceID: ws, OwnerUserID: owner,
		WorkloadKind: observabilityrun.WorkloadKindDevelopmentMachine, From: now.Add(-89 * 24 * time.Hour), To: now.Add(24 * time.Hour),
		Limit: 20, Offset: c.page[key]}
	page, err := c.runs.Query(ctx, query)
	if err != nil {
		return err
	}
	count, scanned := 0, 0
	var joined error
	for _, run := range page.Items {
		if count >= 4 || ctx.Err() != nil {
			break
		}
		scanned++
		if run.SourceEpoch == "" || run.Availability != observabilityrun.AvailabilityDegraded && run.Availability != observabilityrun.AvailabilityPartial {
			continue
		}
		count++
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, detailErr := c.detail.GetObservabilityRun(callCtx, ws, run.RunID)
		cancel()
		joined = errors.Join(joined, detailErr)
	}
	c.page[key] = query.Offset + scanned
	if c.page[key] >= page.Total {
		c.page[key] = 0
	}
	return joined
}
