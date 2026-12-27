package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// ProjectPurgePlan 是持久删除意图，目录边界只接受权威项目与已绑定会话。
type ProjectPurgePlan struct {
	Project       api.Project       `json:"project"`
	Conversations []string          `json:"conversations"`
	Threads       []api.Thread      `json:"threads"`
	Directories   map[string]string `json:"directories"`
}

// ProjectPurgeWorkspace 在打开意图事务前用 ReservePurge 排空文件请求，随后 Prepare 验证所有权。
// 预约覆盖目录身份捕获、意图提交与幂等 Remove；释放后由持久删除意图拒绝新请求。
// 等待预约时不能持有 SQLite 连接；失败后数据保持封禁，相同命令可跨进程重试。
type ProjectPurgeWorkspace interface {
	ReservePurge(context.Context, string, string) (func(), error)
	Prepare(context.Context, ProjectPurgePlan) error
	Remove(context.Context, ProjectPurgePlan) error
}

// SetProjectPurgeWorkspace 在服务启动前安装可信清理边界。
func (s *Store) SetProjectPurgeWorkspace(workspace ProjectPurgeWorkspace) {
	s.purgeWorkspace = workspace
}

func (s *Store) initPurgeGuards(ctx context.Context) error {
	// 数据库触发器封住不经过 project()/conversation() 的异步写入口，包括 clone claim 和事件追加。
	guards := map[string]string{"conversations": "json_extract(NEW.document,'$.projectId')", "project_threads": "NEW.project", "project_repository_clones": "NEW.project", "legacy_project_repository_clones": "NEW.project"}
	for _, table := range []string{"project_dispatch_records", "project_dispatch_authorities", "project_source_events", "project_source_state"} {
		guards[table] = "NEW.project"
	}
	for _, table := range []string{"thread_admission_closures", "project_thread_deliveries", "project_thread_reviews"} {
		guards[table] = "(SELECT project FROM project_threads WHERE id=NEW.thread)"
	}
	for _, table := range []string{"messages", "turns", "events", "requests", "collaboration", "collaboration_receipts", "collaboration_batches", "collaboration_stops", "user_questions", "queue_controls", "main_inputs", "thread_pass_states", "thread_member_waits", "member_invocations"} {
		guards[table] = "(SELECT json_extract(document,'$.projectId') FROM conversations WHERE id=NEW.conversation)"
	}
	for table, expression := range guards {
		for _, action := range []string{"INSERT", "UPDATE"} {
			// #nosec G201 -- table/action/expression are compile-time allowlists, never request input.
			statement := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS purge_guard_%s_%s BEFORE %s ON %s WHEN EXISTS(SELECT 1 FROM project_purges WHERE project=%s ) BEGIN SELECT RAISE(ABORT,'project purge in progress'); END`, table, action, action, table, expression)
			if _, err := s.db.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	_, err := s.db.ExecContext(ctx, `CREATE TRIGGER IF NOT EXISTS purge_project_recreate BEFORE INSERT ON projects WHEN EXISTS(SELECT 1 FROM project_purges WHERE project=NEW.id) BEGIN SELECT RAISE(ABORT,'project was purged'); END;
	CREATE TRIGGER IF NOT EXISTS purge_conversation_recreate BEFORE INSERT ON conversations WHEN EXISTS(SELECT 1 FROM project_purges p,json_each(p.document,'$.conversations') c WHERE p.workspace=NEW.workspace AND c.value=NEW.id) BEGIN SELECT RAISE(ABORT,'conversation was purged'); END`)
	return err
}

// missingPurgeConversation 区分新会话与已永久删除的旧绑定，防止目录解析退回普通会话并重建资料。
func missingPurgeConversation(ctx context.Context, q queryer, workspace, id string) error {
	var purged bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_purges p,json_each(p.document,'$.conversations') c WHERE p.workspace=? AND c.value=?)`, workspace, id).Scan(&purged); err != nil {
		return err
	}
	if purged {
		return ErrConflict
	}
	return ErrNotFound
}

func (s *Store) purgeProject(ctx context.Context, q api.Request) (api.ProjectPurgeResult, error) {
	s.purgeMu.Lock()
	defer s.purgeMu.Unlock()
	result := api.ProjectPurgeResult{ProjectID: q.ProjectID}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	input, fingerprint, err := parseProjectPurge(q)
	if err != nil {
		return result, err
	}
	release, err := s.reservePurgeCommand(ctx, q, input, fingerprint)
	if err != nil {
		return purgeStartResult(result, err)
	}
	defer release()
	plan, complete, err := s.loadPurgeIntent(ctx, q, input, fingerprint)
	if err != nil {
		return purgeStartResult(result, err)
	}
	result.ConversationIDs = plan.Conversations
	if complete {
		result.Purged = true
		return result, nil
	}
	if err = s.executeProjectPurge(ctx, q, plan, release); err != nil {
		return result, errors.Join(err, s.recordPurgeFailure(ctx, plan.Project))
	}
	result.Purged = true
	return result, nil
}

func (s *Store) reserveProjectPurge(ctx context.Context, workspace, project string) (func(), error) {
	if s.purgeWorkspace == nil {
		return func() {}, nil
	}
	release, err := s.purgeWorkspace.ReservePurge(ctx, workspace, project)
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(release), nil
}

func (s *Store) executeProjectPurge(ctx context.Context, q api.Request, plan ProjectPurgePlan, release func()) error {
	if err := s.purgeStillExclusive(ctx, plan.Project); err != nil {
		return err
	}
	if s.purgeWorkspace == nil {
		return ErrUnavailable
	}
	if s.cancelPurgeExecutions != nil {
		if err := s.cancelPurgeExecutions(ctx, plan); err != nil {
			return err
		}
	}
	if err := s.purgeWorkspace.Remove(ctx, plan); err != nil {
		return err
	}
	if err := s.WaitProjectPurgeExecutions(ctx, plan); err != nil {
		return err
	}
	// 后续外部记忆清理期间不占用文件准入；已提交的删除意图继续封禁项目。
	release()
	purger, ok := s.projectMemoryBackend().(projectmemory.Purger)
	if !ok {
		return ErrUnavailable
	}
	if err := purger.PurgeProjectMemories(ctx, projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), q.IdempotencyKey); err != nil {
		return mapProjectMemoryBackendError(err)
	}
	if err := s.eraseProjectRecords(ctx, plan); err != nil {
		return err
	}
	// 全局 journal 是可重建副本，删除失败仍保留意图供原命令续作。
	if err := s.ExportJournal(ctx); err != nil {
		return err
	}
	// 权威日志是 append-only；物理清理成功前必须重写基线，消除已删除正文。
	if err := s.CompactJournal(ctx); err != nil {
		return err
	}
	return s.completeProjectPurge(ctx, plan)
}

func (s *Store) completeProjectPurge(ctx context.Context, plan ProjectPurgePlan) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, plan.Project.ID); err != nil {
		return err
	}
	receipt := struct {
		Conversations []string `json:"conversations"`
	}{plan.Conversations}
	if _, err = tx.ExecContext(ctx, `UPDATE project_purges SET state='complete',document=? WHERE project=?`, encode(receipt), plan.Project.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) recordPurgeFailure(ctx context.Context, p api.Project) error {
	p.PurgeState = "failed"
	p.PurgeError = "项目删除未完成，请使用原命令重试。"
	p.UpdatedAt = time.Now().UTC()
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.db.ExecContext(cleanup, `UPDATE projects SET document=? WHERE id=?`, encode(p), p.ID)
	return err
}

func (s *Store) eraseProjectRecords(ctx context.Context, plan ProjectPurgePlan) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = erasePurgeConversations(ctx, tx, plan.Conversations); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_threads WHERE project=?`, plan.Project.ID); err != nil {
		return err
	}
	if err = erasePurgeConversationRows(ctx, tx, plan.Conversations); err != nil {
		return err
	}
	if err = eraseProjectAuxiliary(ctx, tx, plan.Project.ID); err != nil {
		return err
	}
	if err = eraseLegacyProjectMemories(ctx, tx, plan.Project.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_commands WHERE json_valid(response) AND (json_extract(response,'$.projectId')=? OR (operation IN ('project.create','project.update','project.delete','project.main.bind','project.repository.associate') AND json_extract(response,'$.id')=?))`, plan.Project.ID, plan.Project.ID); err != nil {
		return err
	}
	// 压缩前删除项目行并清掉意图里仅用于重试的定位信息之外的正文，
	// 否则 append-only 历史/新 baseline 仍会保留 Instructions 等项目正文。
	if err = sanitizePurgeIntent(ctx, tx, plan); err != nil {
		return err
	}
	return tx.Commit()
}

func erasePurgeConversations(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		if err := erasePurgeConversation(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func eraseProjectAuxiliary(ctx context.Context, tx *sql.Tx, project string) error {
	for _, statement := range []string{`DELETE FROM project_dispatch_records WHERE project=?`, `DELETE FROM project_dispatch_authorities WHERE project=?`, `DELETE FROM project_repository_clones WHERE project=?`, `DELETE FROM legacy_project_repository_clones WHERE project=?`, `DELETE FROM project_source_events WHERE project=?`, `DELETE FROM project_source_state WHERE project=?`} {
		if _, err := tx.ExecContext(ctx, statement, project); err != nil {
			return err
		}
	}
	return nil
}

func sanitizePurgeIntent(ctx context.Context, tx *sql.Tx, plan ProjectPurgePlan) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, plan.Project.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE project_purges SET document=? WHERE project=?`, encode(sanitizePurgePlan(plan)), plan.Project.ID)
	return err
}

// sanitizePurgePlan 只保留续作物理清理所需的定位字段；标题、 Instructions、
// Overview 等正文必须在压缩前从持久意图中移除。
func sanitizePurgePlan(plan ProjectPurgePlan) ProjectPurgePlan {
	sanitized := ProjectPurgePlan{
		Project: api.Project{
			ID: plan.Project.ID, UserID: plan.Project.UserID, Kind: plan.Project.Kind,
			WorkspaceID: plan.Project.WorkspaceID, RootPath: plan.Project.RootPath,
			Revision: plan.Project.Revision, Archived: plan.Project.Archived,
		},
		Conversations: plan.Conversations,
		Directories:   plan.Directories,
	}
	for _, thread := range plan.Threads {
		sanitized.Threads = append(sanitized.Threads, api.Thread{
			ID: thread.ID, Kind: thread.Kind, WorkspaceID: thread.WorkspaceID,
			ProjectID: thread.ProjectID, RootPath: thread.RootPath,
		})
	}
	return sanitized
}

func eraseLegacyProjectMemories(ctx context.Context, tx *sql.Tx, project string) error {
	var legacy int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='project_memories'`).Scan(&legacy); err != nil {
		return err
	}
	if legacy == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM project_memories WHERE project=?`, project)
	return err
}

func erasePurgeConversation(ctx context.Context, tx *sql.Tx, id string) error {
	for _, statement := range []string{
		`DELETE FROM main_inputs WHERE conversation=?`,
		`DELETE FROM user_question_commands WHERE question IN (SELECT id FROM user_questions WHERE conversation=?)`,
		`DELETE FROM user_questions WHERE conversation=?`, `DELETE FROM learning_outbox WHERE turn IN (SELECT id FROM turns WHERE conversation=?)`, `DELETE FROM observability_outbox WHERE turn IN (SELECT id FROM turns WHERE conversation=?)`,
		`DELETE FROM project_thread_deliveries WHERE thread=?`, `DELETE FROM project_thread_reviews WHERE thread=?`, `DELETE FROM thread_admission_closures WHERE thread=?`,
		`DELETE FROM requests WHERE conversation=?`, `DELETE FROM events WHERE conversation=?`, `DELETE FROM messages WHERE conversation=?`, `DELETE FROM queue_controls WHERE conversation=?`,
		`DELETE FROM collaboration_receipts WHERE conversation=?`, `DELETE FROM collaboration_batches WHERE conversation=?`, `DELETE FROM collaboration_stops WHERE conversation=?`, `DELETE FROM thread_member_waits WHERE conversation=?`, `DELETE FROM member_invocations WHERE conversation=?`, `DELETE FROM collaboration WHERE conversation=?`,
		`DELETE FROM turns WHERE conversation=?`,
		`DELETE FROM commands WHERE json_valid(response) AND json_extract(response,'$.id')=?`,
		`DELETE FROM commands WHERE json_valid(response) AND json_extract(response,'$.acceptance.turn.conversationId')=?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) purgeExclusiveRoot(ctx context.Context, tx *sql.Tx, p api.Project) error {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM projects WHERE id<>?`, p.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw []byte
		var other api.Project
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if json.Unmarshal(raw, &other) != nil {
			return ErrInvalid
		}
		if purgeRootsOverlap(p.RootPath, other.RootPath) {
			return fmt.Errorf("%w: project directory is shared with another project", ErrConflict)
		}
	}
	return rows.Err()
}

func (s *Store) purgeRootAvailable(ctx context.Context, tx *sql.Tx, root string) error {
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(document,'$.project.rootPath') FROM project_purges WHERE state<>'complete'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var existing string
		if err = rows.Scan(&existing); err != nil {
			return err
		}
		if purgeRootsOverlap(root, existing) {
			return fmt.Errorf("%w: project directory is being purged", ErrConflict)
		}
	}
	return rows.Err()
}
func purgeRootsOverlap(first, second string) bool {
	a, b := filepath.Clean(first), filepath.Clean(second)
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator))
}

func erasePurgeConversationRows(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) purgeStillExclusive(ctx context.Context, project api.Project) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	return s.purgeExclusiveRoot(ctx, tx, project)
}

func (s *Store) purgeRecreationAllowed(ctx context.Context, tx *sql.Tx, id string) error {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM project_purges WHERE project=?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return ErrConflict
	}
	return nil
}
