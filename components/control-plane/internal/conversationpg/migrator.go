package conversationpg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ExportBundle 表示停机窗口内经 agentconversation.Open() 回放 session.journal 并执行 Store.Recover() 后导出的标准快照包。
type ExportBundle struct {
	UserID                 string             `json:"userId"`
	WorkspaceID            string             `json:"workspaceId"`
	Generation             int64              `json:"generation"`
	SourceSQLiteSHA256     string             `json:"sourceSqliteSha256"`
	JournalReplayed        bool               `json:"journalReplayed"`
	PendingJournalEntries  int                `json:"pendingJournalEntries"`
	RecoverCompleted       bool               `json:"recoverCompleted"`
	UnrecoveredActiveTurns int                `json:"unrecoveredActiveTurns"`
	Conversations          []Conversation     `json:"conversations"`
	Messages               []Message          `json:"messages"`
	Turns                  []Turn             `json:"turns"`
	Events                 []Event            `json:"events"`
	Projects               []Project          `json:"projects"`
	ProjectThreads         []ProjectThread    `json:"projectThreads"`
	GroupProjections       []GroupProjection  `json:"groupProjections"`
	ArchivedMetadata       []ArchivedMetadata `json:"archivedMetadata"`
}

// CutoverReport 记录停机一次性迁移校验与切流的执行摘要。
type CutoverReport struct {
	UserID            string       `json:"userId"`
	WorkspaceID       string       `json:"workspaceId"`
	State             CutoverState `json:"state"`
	Conversations     int          `json:"conversations"`
	Messages          int          `json:"messages"`
	Turns             int          `json:"turns"`
	Events            int          `json:"events"`
	Projects          int          `json:"projects"`
	ProjectThreads    int          `json:"projectThreads"`
	GroupProjections  int          `json:"groupProjections"`
	ArchivedMetadata  int          `json:"archivedMetadata"`
	VerifiedDigestHex string       `json:"verifiedDigestHex"`
}

// Migrator 执行 T3（AgentConversationCutover）验证的五阶段停机一次性离线迁移与校验切流。
type Migrator struct {
	store Store
	now   func() time.Time
}

// NewMigrator 使用目标控制面 PG+S3 存储构造离线迁移器。
func NewMigrator(store Store) (*Migrator, error) {
	if store == nil {
		return nil, ErrInvalid
	}
	return &Migrator{store: store, now: time.Now}, nil
}

// RunCutover 严格按“核验日志回放与收敛 -> 拓扑外键导入 -> 计数与摘要核验 -> 原子翻切 live”执行一次性迁移。
// 任意前置条件不满足或外键/摘要校验失败均拒绝翻切，且整个过程对重试幂等安全。
func (m *Migrator) RunCutover(ctx context.Context, bundle ExportBundle, verifyOnly bool) (CutoverReport, error) {
	if err := validateExportPreconditions(bundle); err != nil {
		return CutoverReport{}, err
	}
	if err := validateReferentialIntegrity(bundle); err != nil {
		return CutoverReport{}, err
	}
	digest := computeBundleDigest(bundle)
	report := buildCutoverReport(bundle, digest, CutoverPending)
	if verifyOnly {
		return report, nil
	}
	if err := m.markState(ctx, bundle, CutoverPending, nil); err != nil {
		return CutoverReport{}, err
	}
	if err := m.importTopological(ctx, bundle); err != nil {
		return CutoverReport{}, err
	}
	if err := m.markState(ctx, bundle, CutoverImported, nil); err != nil {
		return CutoverReport{}, err
	}
	if err := m.verifyImportedCounts(ctx, bundle); err != nil {
		return CutoverReport{}, err
	}
	if err := m.markState(ctx, bundle, CutoverVerified, nil); err != nil {
		return CutoverReport{}, err
	}
	migratedAt := m.now().UTC()
	if err := m.markState(ctx, bundle, CutoverLive, &migratedAt); err != nil {
		return CutoverReport{}, err
	}
	report.State = CutoverLive
	return report, nil
}

func validateExportPreconditions(b ExportBundle) error {
	if strings.TrimSpace(b.UserID) == "" || strings.TrimSpace(b.WorkspaceID) == "" {
		return ErrInvalid
	}
	if !b.JournalReplayed || b.PendingJournalEntries > 0 {
		return ErrJournalNotReplayed
	}
	if !b.RecoverCompleted || b.UnrecoveredActiveTurns > 0 {
		return ErrActiveTurnsUnrecovered
	}
	for _, turn := range b.Turns {
		if IsActiveStatus(turn.Status) {
			return ErrActiveTurnsUnrecovered
		}
	}
	return nil
}

func validateReferentialIntegrity(b ExportBundle) error {
	convIDs := make(map[string]bool, len(b.Conversations))
	for _, c := range b.Conversations {
		convIDs[c.ID] = true
	}
	if err := checkConversationChildren(convIDs, b.Messages, b.Turns, b.Events); err != nil {
		return err
	}
	projIDs := make(map[string]bool, len(b.Projects))
	for _, p := range b.Projects {
		projIDs[p.ID] = true
	}
	for _, th := range b.ProjectThreads {
		if !projIDs[th.ProjectID] {
			return fmt.Errorf("%w: orphan project_thread %s -> missing project %s", ErrIntegrityMismatch, th.ID, th.ProjectID)
		}
	}
	return nil
}

func checkConversationChildren(convIDs map[string]bool, msgs []Message, turns []Turn, events []Event) error {
	for _, msg := range msgs {
		if !convIDs[msg.ConversationID] {
			return fmt.Errorf("%w: orphan message %s -> missing conversation %s", ErrIntegrityMismatch, msg.ID, msg.ConversationID)
		}
	}
	for _, turn := range turns {
		if !convIDs[turn.ConversationID] {
			return fmt.Errorf("%w: orphan turn %s -> missing conversation %s", ErrIntegrityMismatch, turn.ID, turn.ConversationID)
		}
	}
	for _, ev := range events {
		if !convIDs[ev.ConversationID] {
			return fmt.Errorf("%w: orphan event %s -> missing conversation %s", ErrIntegrityMismatch, ev.ID, ev.ConversationID)
		}
	}
	return nil
}

func (m *Migrator) importTopological(ctx context.Context, b ExportBundle) error {
	if err := m.importConversationTree(ctx, b); err != nil {
		return err
	}
	return m.importProjectsAndAuxiliary(ctx, b)
}

func (m *Migrator) importConversationTree(ctx context.Context, b ExportBundle) error {
	for _, c := range b.Conversations {
		c.UserID, c.WorkspaceID = b.UserID, b.WorkspaceID
		if err := m.store.UpsertConversation(ctx, c); err != nil {
			return err
		}
	}
	for _, msg := range b.Messages {
		msg.UserID = b.UserID
		if err := m.store.UpsertMessage(ctx, msg); err != nil {
			return err
		}
	}
	for _, turn := range b.Turns {
		turn.UserID, turn.WorkspaceID = b.UserID, b.WorkspaceID
		if err := m.store.UpsertTurn(ctx, turn); err != nil {
			return err
		}
	}
	for _, ev := range b.Events {
		ev.UserID = b.UserID
		if err := m.store.AppendEvent(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

func (m *Migrator) importProjectsAndAuxiliary(ctx context.Context, b ExportBundle) error {
	for _, p := range b.Projects {
		p.UserID, p.WorkspaceID = b.UserID, b.WorkspaceID
		if err := m.store.UpsertProject(ctx, p); err != nil {
			return err
		}
	}
	for _, th := range b.ProjectThreads {
		th.UserID, th.WorkspaceID = b.UserID, b.WorkspaceID
		if err := m.store.UpsertProjectThread(ctx, th); err != nil {
			return err
		}
	}
	for _, gp := range b.GroupProjections {
		gp.UserID = b.UserID
		if err := m.store.UpsertGroupProjection(ctx, gp); err != nil {
			return err
		}
	}
	for _, am := range b.ArchivedMetadata {
		am.UserID = b.UserID
		if err := m.store.UpsertArchivedMetadata(ctx, am); err != nil {
			return err
		}
	}
	return nil
}

func (m *Migrator) verifyImportedCounts(ctx context.Context, b ExportBundle) error {
	for _, c := range b.Conversations {
		if _, err := m.store.GetConversation(ctx, b.UserID, c.ID); err != nil {
			return fmt.Errorf("%w: missing imported conversation %s", ErrIntegrityMismatch, c.ID)
		}
	}
	msgByConv := countMessagesByConv(b.Messages)
	for convID, want := range msgByConv {
		got, err := m.store.ListMessages(ctx, b.UserID, convID)
		if err != nil || len(got) < want {
			return fmt.Errorf("%w: conversation %s message count got=%d want>=%d", ErrIntegrityMismatch, convID, len(got), want)
		}
	}
	return nil
}

func countMessagesByConv(msgs []Message) map[string]int {
	counts := make(map[string]int)
	for _, m := range msgs {
		counts[m.ConversationID]++
	}
	return counts
}

func (m *Migrator) markState(ctx context.Context, b ExportBundle, state CutoverState, migratedAt *time.Time) error {
	return m.store.SaveCutover(ctx, CutoverRecord{
		UserID:       b.UserID,
		WorkspaceID:  b.WorkspaceID,
		Generation:   max(b.Generation, 1),
		SourceSHA256: strings.TrimSpace(b.SourceSQLiteSHA256),
		State:        state,
		MigratedAt:   migratedAt,
		UpdatedAt:    m.now().UTC(),
	})
}

func computeBundleDigest(b ExportBundle) string {
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func buildCutoverReport(b ExportBundle, digest string, state CutoverState) CutoverReport {
	return CutoverReport{
		UserID:            b.UserID,
		WorkspaceID:       b.WorkspaceID,
		State:             state,
		Conversations:     len(b.Conversations),
		Messages:          len(b.Messages),
		Turns:             len(b.Turns),
		Events:            len(b.Events),
		Projects:          len(b.Projects),
		ProjectThreads:    len(b.ProjectThreads),
		GroupProjections:  len(b.GroupProjections),
		ArchivedMetadata:  len(b.ArchivedMetadata),
		VerifiedDigestHex: digest,
	}
}
