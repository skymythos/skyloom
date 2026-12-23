package workspaceagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	InboxReasonSandboxStopped  = "sandbox_stopped"
	InboxReasonSandboxStarting = "sandbox_starting"
)

type InboxSourceStatus struct {
	Source  string `json:"source"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	HasMore bool   `json:"hasMore"`
}

// NativeInboxPage 不提供跨存储总数或快照保证；缺失来源时不推进游标，避免跳过未读取事项。
type NativeInboxPage struct {
	Items           []api.InboxItem     `json:"items"`
	Count           *int                `json:"count"`
	Coverage        string              `json:"coverage"`
	AsOf            time.Time           `json:"asOf"`
	NextCursor      string              `json:"nextCursor,omitempty"`
	Sources         []InboxSourceStatus `json:"sources"`
	MissingItemIDs  []string            `json:"missingItemIds"`
	SnapshotVersion string              `json:"-"`
}

type inboxRepository interface {
	ListInbox(context.Context, string, string, api.InboxQuery) (NativeInboxPage, error)
}

type skybotSandboxFallbackFunc func(context.Context) (exists bool, reason string, ok bool)

type inboxSandboxClassifier interface {
	PersonalSandboxInboxFallback(context.Context, iam.Principal) (exists bool, reason string, ok bool)
}

type sandboxAwareInboxRepository interface {
	listInboxWithSandbox(context.Context, string, string, api.InboxQuery, skybotSandboxFallbackFunc) (NativeInboxPage, error)
}

// ListInbox 只读取已认证 Owner 在当前工作区的原生问题与动作提案；动作仍由原领域接口执行。
func (a *Application) ListInbox(ctx context.Context, p iam.Principal, workspace string, q api.InboxQuery) (NativeInboxPage, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspace) {
		return NativeInboxPage{}, ErrForbidden
	}
	if strings.TrimSpace(workspace) == "" || !q.Valid() {
		return NativeInboxPage{}, ErrInvalid
	}
	if a == nil || a.turns == nil {
		return NativeInboxPage{}, ErrCapabilityUnavailable
	}
	if fallback := a.skybotSandboxFallback(p); fallback != nil {
		if aware, ok := a.turns.repository.(sandboxAwareInboxRepository); ok {
			return aware.listInboxWithSandbox(ctx, p.SubjectID, workspace, q, fallback)
		}
	}
	r, ok := a.turns.repository.(inboxRepository)
	if !ok {
		return NativeInboxPage{}, ErrCapabilityUnavailable
	}
	return r.ListInbox(ctx, p.SubjectID, workspace, q)
}

func (a *Application) skybotSandboxFallback(p iam.Principal) skybotSandboxFallbackFunc {
	if a == nil || a.sandboxCoordinator == nil {
		return nil
	}
	if classifier, ok := a.sandboxCoordinator.(inboxSandboxClassifier); ok {
		return func(ctx context.Context) (bool, string, bool) {
			return classifier.PersonalSandboxInboxFallback(ctx, p)
		}
	}
	return func(ctx context.Context) (bool, string, bool) {
		snapshot, err := a.sandboxCoordinator.PersonalSandboxState(ctx, p)
		if err != nil {
			return false, "", false
		}
		return classifyPersonalSandboxSnapshot(snapshot)
	}
}

func classifyPersonalSandboxSnapshot(snapshot PersonalSandboxSnapshot) (bool, string, bool) {
	if snapshot.RecoveryRequired {
		return true, "", false
	}
	if !snapshot.Exists {
		return false, "", true
	}
	if snapshot.Stopped && snapshot.ColdOrWaking {
		return true, InboxReasonSandboxStopped, true
	}
	if snapshot.Waking || (snapshot.Stopped && !snapshot.ColdOrWaking) {
		return true, InboxReasonSandboxStarting, true
	}
	return true, "", false
}

// ParseInboxCursor 对外游标只封装稳定排序键，不持有授权或执行状态。
func ParseInboxCursor(value string) (*api.InboxCursor, error) {
	if value == "" {
		return nil, nil
	}
	if len(value) > 1000 {
		return nil, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, ErrInvalid
	}
	var cursor api.InboxCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.CreatedAt.IsZero() || cursor.ID == "" || len(cursor.ID) > 300 {
		return nil, ErrInvalid
	}
	return &cursor, nil
}

func (r *PostgresRepository) ListInbox(ctx context.Context, user, workspace string, q api.InboxQuery) (NativeInboxPage, error) {
	reads := []inboxRead{}
	if len(q.ItemIDs) > 0 || q.Source != "skybot" {
		batch, err := r.assistantInbox(ctx, user, workspace, q)
		reads = append(reads, inboxRead{source: "assistant", batch: batch, err: err})
	}
	if len(q.ItemIDs) > 0 || q.Source != "assistant" {
		reads = append(reads, inboxRead{source: "skybot", err: ErrCapabilityUnavailable})
	}
	if ctx.Err() != nil {
		return NativeInboxPage{}, ctx.Err()
	}
	return mergeInbox(q, reads), nil
}

func (r *LocalConversationRepository) ListInbox(ctx context.Context, user, workspace string, q api.InboxQuery) (NativeInboxPage, error) {
	return r.listInboxWithSandbox(ctx, user, workspace, q, nil)
}

func (r *LocalConversationRepository) listInboxWithSandbox(ctx context.Context, user, workspace string, q api.InboxQuery, sandboxFallback skybotSandboxFallbackFunc) (NativeInboxPage, error) {
	reads := []inboxRead{}
	if len(q.ItemIDs) > 0 || q.Source != "skybot" {
		batch, err := r.assistantInbox(ctx, user, workspace, q)
		reads = append(reads, inboxRead{source: "assistant", batch: batch, err: err})
	}
	if len(q.ItemIDs) > 0 || q.Source != "assistant" {
		reads = append(reads, r.readSkybotInbox(ctx, user, workspace, q, sandboxFallback))
	}
	if ctx.Err() != nil {
		return NativeInboxPage{}, ctx.Err()
	}
	return mergeInbox(q, reads), nil
}

func (r *LocalConversationRepository) readSkybotInbox(ctx context.Context, user, workspace string, q api.InboxQuery, sandboxFallback skybotSandboxFallbackFunc) inboxRead {
	if r.usePGAuthority() {
		return inboxRead{source: "skybot", batch: api.InboxBatch{Items: []api.InboxItem{}, SnapshotVersion: "pg-empty-v1"}}
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	var batch api.InboxBatch
	value, err := json.Marshal(q)
	if err == nil {
		err = r.call(callCtx, user, api.Request{Operation: api.OperationInboxList, WorkspaceID: workspace, Value: value}, &batch)
	}
	cancel()
	if err == nil {
		return inboxRead{source: "skybot", batch: batch}
	}
	return fallbackSkybotInbox(ctx, err, sandboxFallback)
}

func fallbackSkybotInbox(ctx context.Context, callErr error, sandboxFallback skybotSandboxFallbackFunc) inboxRead {
	if ctx.Err() != nil || sandboxFallback == nil || !errors.Is(callErr, ErrAgentServerUnavailable) {
		return inboxRead{source: "skybot", err: callErr}
	}
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return inboxRead{source: "skybot", err: callErr}
	}
	stateCtx, stateCancel := context.WithTimeout(ctx, 3*time.Second)
	exists, reason, ok := sandboxFallback(stateCtx)
	stateCancel()
	if !ok {
		return inboxRead{source: "skybot", err: callErr}
	}
	if !exists {
		return inboxRead{source: "skybot", batch: api.InboxBatch{Items: []api.InboxItem{}, SnapshotVersion: "sandbox-uncreated-v1"}}
	}
	return inboxRead{source: "skybot", err: callErr, reason: reason}
}

type inboxRead struct {
	source string
	batch  api.InboxBatch
	err    error
	reason string
}

func mergeInbox(q api.InboxQuery, reads []inboxRead) NativeInboxPage {
	page := NativeInboxPage{Count: nil, Coverage: "partial", AsOf: time.Now().UTC(), Sources: []InboxSourceStatus{}, MissingItemIDs: []string{}}
	items := []api.InboxItem{}
	ready := map[string]bool{}
	complete := true
	more := false
	for _, read := range reads {
		status := "ready"
		reason := ""
		if read.err != nil {
			status = "unavailable"
			reason = read.reason
			complete = false
		} else {
			items = append(items, read.batch.Items...)
			ready[read.source] = true
			more = more || read.batch.HasMore
		}
		page.Sources = append(page.Sources, InboxSourceStatus{Source: read.source, Status: status, Reason: reason, HasMore: read.batch.HasMore})
	}
	batch := api.PageInbox(items, q)
	page.Items = batch.Items
	more = more || batch.HasMore
	if q.Source == "skybot" && len(q.ItemIDs) == 0 && len(reads) == 1 && ready["skybot"] && (!more || len(page.Items) > 0) {
		page.SnapshotVersion = reads[0].batch.SnapshotVersion
	}
	if len(q.ItemIDs) == 0 && complete && more && len(page.Items) > 0 {
		last := page.Items[len(page.Items)-1]
		raw, _ := json.Marshal(api.InboxCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	page.MissingItemIDs = inboxMissingReferences(q, page.Items, ready)
	return page
}

func inboxMissingReferences(q api.InboxQuery, items []api.InboxItem, ready map[string]bool) []string {
	missing := []string{}
	found := map[string]bool{}
	for _, item := range items {
		found[item.ID] = true
	}
	for _, id := range q.ItemIDs {
		source := "assistant"
		if strings.HasPrefix(id, "skybot-") {
			source = "skybot"
		}
		if !found[id] && ready[source] {
			missing = append(missing, id)
		}
	}
	return missing
}
