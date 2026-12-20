package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ThreadWorkspace 持久意图之后修改目录；失败保留关系，Cleanup 仅以 ErrConflict 表示无副作用拒绝。
type ThreadWorkspace interface {
	Prepare(context.Context, api.Thread) (api.Thread, error)
	Cleanup(context.Context, api.Thread, bool) (api.Thread, error)
}

// SetThreadWorkspace 在开放服务之前安装目录边界。
func (s *Store) SetThreadWorkspace(workspace ThreadWorkspace) {
	// 启动配置不取消；无超时的单令牌申请不会返回错误。
	_ = s.threadMu.Acquire(context.Background(), 1)
	defer s.threadMu.Release(1)
	s.threadWorkspace = workspace
}

func (s *Store) initThreads(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS project_threads (
		id TEXT PRIMARY KEY REFERENCES conversations(id), workspace TEXT NOT NULL,
		project TEXT NOT NULL REFERENCES projects(id), parent TEXT NOT NULL REFERENCES conversations(id),
		state TEXT NOT NULL, revision INTEGER NOT NULL, document BLOB NOT NULL);
		CREATE INDEX IF NOT EXISTS threads_project ON project_threads(workspace,project);
 CREATE TABLE IF NOT EXISTS project_thread_deliveries(id TEXT PRIMARY KEY,thread TEXT NOT NULL,document BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS thread_admission_closures(workspace TEXT NOT NULL,key TEXT NOT NULL,thread TEXT NOT NULL,document BLOB NOT NULL,PRIMARY KEY(workspace,key));
 CREATE TABLE IF NOT EXISTS project_thread_reviews(id TEXT PRIMARY KEY,thread TEXT NOT NULL,document BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS thread_supervision_running ON turns(id,conversation) WHERE status='running' AND COALESCE(json_extract(document,'$.threadSourceTurnId'),'')<>'' AND COALESCE(json_extract(document,'$.workItemId'),'')<>'';
 CREATE INDEX IF NOT EXISTS thread_attention_budget ON collaboration_receipts(json_extract(document,'$.sessionId'),json_extract(document,'$.executionGeneration')) WHERE json_extract(document,'$.status')='attention_required';`)
	if err != nil {
		return err
	}
	return s.initProjectSourceEvents(ctx)
}

// Thread 返回包括清理历史在内的持久记录；普通会话返回 ErrNotFound。
func (s *Store) Thread(ctx context.Context, workspaceID, id string) (api.Thread, error) {
	return s.thread(ctx, s.db, workspaceID, id)
}

const threadProjection = `SELECT th.document,
	(SELECT count(*) FROM turns WHERE conversation=th.id AND status IN ('queued','running')),
	COALESCE((SELECT status FROM turns WHERE conversation=th.id ORDER BY ordinal DESC LIMIT 1),'')
	FROM project_threads th `

func (s *Store) thread(ctx context.Context, q queryer, workspaceID, id string) (api.Thread, error) {
	if !validID(workspaceID) || !validID(id) {
		return api.Thread{}, ErrInvalid
	}
	var raw []byte
	var active int
	var last string
	err := q.QueryRowContext(ctx, threadProjection+`WHERE th.id=? AND th.workspace=?`, id, workspaceID).Scan(&raw, &active, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Thread{}, ErrNotFound
	}
	if err != nil {
		return api.Thread{}, err
	}
	var thread api.Thread
	if json.Unmarshal(raw, &thread) != nil {
		return thread, ErrInvalid
	}
	if thread.Context.Project.UserID != s.owner || thread.WorkspaceID != workspaceID {
		return thread, ErrForbidden
	}
	thread.ActiveTurnCount, thread.LastTurnStatus = active, last
	if err = s.projectThreadOverview(ctx, q, &thread); err != nil {
		return thread, err
	}
	normalizeThreadRequiredArrays(&thread)
	return thread, nil
}

// ThreadOperation 只接收显式项目线程命令，不接受任意存储或文件操作。
func (s *Store) ThreadOperation(ctx context.Context, q api.Request) (any, error) {
	if !validID(q.WorkspaceID) || !validID(q.ProjectID) {
		return nil, ErrInvalid
	}
	switch q.Operation {
	case "project.thread.lookup":
		return s.lookupThreadCreation(ctx, q)
	case "project.thread.list":
		return s.listThreads(ctx, q)
	case "project.thread.delivery.get":
		return s.getThreadDelivery(ctx, q)
	case "project.thread.get":
		return s.requestedThread(ctx, s.db, q)
	}
	ctx, done, err := s.threadTasks.begin(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer done()
	if err = s.threadMu.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.threadMu.Release(1)
	if _, err := s.project(ctx, s.db, q.WorkspaceID, q.ProjectID, true); err != nil {
		return nil, err
	}
	if q.ConversationID != "" && q.Operation != "project.thread.archive" {
		th, err := s.thread(ctx, s.db, q.WorkspaceID, q.ConversationID)
		if err == nil && th.Kind == "discussion" {
			return nil, ErrConflict
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	switch q.Operation {
	case "project.thread.create", "project.thread.resume":
		return s.createThread(ctx, q)
	case "project.thread.admission.close":
		return s.closeThreadAdmission(ctx, q)
	case "project.thread.delivery.capture":
		return s.captureThreadDelivery(ctx, q)
	case "project.thread.operation":
		return s.bindThreadOperation(ctx, q)
	case "project.thread.archive":
		return s.archiveThread(ctx, q)
	case "project.thread.review":
		return s.reviewThread(ctx, q)
	case "project.thread.cleanup":
		return s.cleanupThread(ctx, q)
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) requestedThread(ctx context.Context, query queryer, q api.Request) (api.Thread, error) {
	if _, err := s.project(ctx, query, q.WorkspaceID, q.ProjectID, true); err != nil {
		return api.Thread{}, err
	}
	thread, err := s.thread(ctx, query, q.WorkspaceID, q.ConversationID)
	if err == nil && thread.ProjectID != q.ProjectID {
		return api.Thread{}, ErrNotFound
	}
	return thread, err
}

func (s *Store) listThreads(ctx context.Context, q api.Request) ([]api.Thread, error) {
	if _, err := s.project(ctx, s.db, q.WorkspaceID, q.ProjectID, true); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, threadProjection+`WHERE th.workspace=? AND th.project=? ORDER BY json_extract(th.document,'$.createdAt'),th.id`, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	threads := []api.Thread{}
	for rows.Next() {
		var raw []byte
		var thread api.Thread
		var active int
		var last string
		if err = rows.Scan(&raw, &active, &last); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &thread) != nil {
			return nil, ErrInvalid
		}
		thread.ActiveTurnCount, thread.LastTurnStatus = active, last
		threads = append(threads, thread)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	for i := range threads {
		if err = s.projectThreadOverview(ctx, s.db, &threads[i]); err != nil {
			return nil, err
		}
		normalizeThreadRequiredArrays(&threads[i])
	}
	return threads, nil
}

func saveThread(ctx context.Context, tx *sql.Tx, thread api.Thread) error {
	thread.ActiveTurnCount, thread.LastTurnStatus = 0, ""
	thread.Overview = nil
	_, err := tx.ExecContext(ctx, `UPDATE project_threads SET document=?,state=?,revision=? WHERE id=? AND workspace=?`, encode(thread), thread.State, thread.Revision, thread.ID, thread.WorkspaceID)
	return err
}

func (s *Store) settleThread(ctx context.Context, thread api.Thread, result api.Thread, next api.ThreadState) (api.Thread, error) {
	if result.ID == thread.ID {
		thread.RootPath = result.RootPath
		if result.Repositories != nil {
			thread.Repositories = result.Repositories
		}
	}
	thread.State = next
	thread.Revision++
	thread.UpdatedAt = time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return thread, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = saveThread(ctx, tx, thread); err != nil {
		return thread, err
	}
	if err = tx.Commit(); err != nil {
		return thread, err
	}
	return s.Thread(ctx, thread.WorkspaceID, thread.ID)
}

func (s *Store) lookupThreadCreation(ctx context.Context, q api.Request) (api.Thread, error) {
	if !validID(q.ConversationID) {
		return api.Thread{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Thread{}, err
	}
	defer func() { _ = tx.Rollback() }()
	_, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, "project.thread.create", threadFingerprint(q))
	if err != nil {
		return api.Thread{}, err
	}
	if !replay {
		return api.Thread{}, ErrNotFound
	}
	return s.requestedThread(ctx, tx, q)
}

func threadFingerprint(q api.Request) string {
	return digest(struct {
		Project, Conversation string
		Value                 json.RawMessage
		Revision              uint64
		Source                string
	}{q.ProjectID, q.ConversationID, q.Value, q.ExpectedRevision, q.TurnID})
}
